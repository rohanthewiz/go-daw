package audio

import (
	"math"
	"sync/atomic"
)

// Metronome tempo range, shared with the BPM input (30–300) and the settings
// validator. The floor also bounds the published samples-to-next-beat value:
// one beat at 30 bpm and 192 kHz is 384000 samples, well inside the 24 bits
// metroClock.pub reserves for it.
const (
	MetroMinBPM = 30.0
	MetroMaxBPM = 300.0
)

// metroClock is the engine-side beat clock (N-021). It replaces the browser's
// setTimeout chain: the audio callback counts samples to the next beat and
// starts each click on the exact frame it falls on, so beat spacing is exact
// to the sample whatever the browser, the network, or the OS scheduler is
// doing. The browser only starts, stops, and retunes it.
//
//	block k                  block k+1                block k+2
//	|··········●·············|·························|····●··············
//	           ^ toNext < n: click starts at ceil(toNext), then toNext += spb
//	           ◄──────────────── spb (samples per beat) ────────►
//
// toNext keeps its fractional part from beat to beat, so a tempo whose beat
// length is not a whole number of samples (127 bpm at 48 kHz is 22677.17)
// rounds each click to the nearest following frame without the error ever
// accumulating into drift.
//
// Realtime contract: the fields above the divider are the only cross-thread
// state, all atomics. The control plane writes on/bpm/perBar/phaseReq; the
// audio thread writes pub. Everything below the divider belongs to the
// audio thread alone.
type metroClock struct {
	on       atomic.Bool
	bpmBits  atomic.Uint64 // math.Float64bits of the tempo, already clamped
	perBar   atomic.Int32  // beats per bar; beat 0 of each bar is accented
	phaseReq atomic.Uint64 // bumped by Rephase; the audio thread acts on change

	// pub is the clock's state at the end of the last block it ran, packed
	// into one word so a reader never sees a beat count from one block next
	// to a countdown from another:
	//
	//	bits 63..32  beats sounded in this run (0 = no block has run yet)
	//	bits 31..24  bar position of the next beat (0 = accent)
	//	bits 23..0   samples from that block's end to the next beat
	pub atomic.Uint64

	// ---- audio thread only ----
	running   bool    // on, as of the last block (detects off→on to restart)
	seenPhase uint64  // last phaseReq acted on
	beat      uint64  // beats sounded since the run started
	toNext    float64 // samples from the current block's start to the next beat
	spb       float64 // samples per beat currently in effect

	sampleRate float64
}

// MetroState is the metronome's control-plane view: what the UI renders and
// what /api/metronome reports and pushes.
type MetroState struct {
	On    bool
	BPM   float64
	Beats int // beats per bar
}

// MetroPos is where the running clock stands, for the UI's beat flash.
// Beat == 0 means the audio thread has not run a block of this run yet (the
// engine is starting, or not running at all), so ToNext means nothing.
type MetroPos struct {
	Beat   uint64 // beats sounded in this run
	BarPos int    // bar position of the next beat; 0 = the accent
	ToNext int    // samples until the next beat, as of the last block
}

func (m *metroClock) init(sampleRate float64) {
	m.sampleRate = sampleRate
	m.bpmBits.Store(math.Float64bits(120))
	m.perBar.Store(4)
}

// Set updates the tempo and meter and turns the clock on or off. Control
// plane; wait-free for the audio thread. BPM is clamped to the input's range
// and non-positive beats-per-bar falls back to 4, so the audio thread never
// has to guard against a zero or runaway beat length.
//
// Turning the clock on resets pub before raising on: the previous run's beat
// count would otherwise sit in pub until the first block, and a UI reading
// it would flash a beat that is not happening. With pub at zero the reader
// sees "not started yet" (Beat == 0) instead.
func (m *metroClock) Set(st MetroState) {
	bpm := st.BPM
	if !(bpm >= MetroMinBPM) { // also catches NaN
		bpm = MetroMinBPM
	}
	if bpm > MetroMaxBPM {
		bpm = MetroMaxBPM
	}
	m.bpmBits.Store(math.Float64bits(bpm))
	per := st.Beats
	if per < 1 {
		per = 4
	}
	m.perBar.Store(int32(per))
	if st.On && !m.on.Load() {
		m.pub.Store(0)
	}
	m.on.Store(st.On)
}

// Rephase moves the next beat to one full beat after the block in which the
// audio thread sees the request, keeping the bar position. Tap tempo uses it
// so the click falls in step with the hand rather than keeping its old phase
// at the new tempo. Control plane; a no-op while the clock is off.
func (m *metroClock) Rephase() { m.phaseReq.Add(1) }

// State reads back what Set stored.
func (m *metroClock) State() MetroState {
	return MetroState{
		On:    m.on.Load(),
		BPM:   math.Float64frombits(m.bpmBits.Load()),
		Beats: int(m.perBar.Load()),
	}
}

// Pos unpacks pub. Control plane; wait-free.
func (m *metroClock) Pos() MetroPos {
	p := m.pub.Load()
	return MetroPos{
		Beat:   p >> 32,
		BarPos: int(p >> 24 & 0xff),
		ToNext: int(p & 0xffffff),
	}
}

// sync picks up control-plane changes once per block. Audio thread only.
// Reports whether the clock runs this block.
func (m *metroClock) sync() bool {
	on := m.on.Load()
	spb := m.sampleRate * 60 / math.Float64frombits(m.bpmBits.Load())
	if spb < 1 {
		// Only reachable with a nonsense sample rate. Without it the beat
		// loop in clickGen.Render would never advance and hang the
		// callback.
		spb = 1
	}

	switch {
	case !on:
		m.running = false
		return false
	case !m.running:
		// Off → on: a fresh run starts on the accent, at this block's
		// first frame. A pending rephase from before the start is moot.
		m.running = true
		m.beat = 0
		m.toNext = 0
		m.spb = spb
		m.seenPhase = m.phaseReq.Load()
		return true
	}

	// Tempo change mid-beat: keep the fraction of the beat still to go, the
	// way a DAW's tempo change keeps the beat position continuous. Halfway
	// to the next beat at 120 bpm becomes halfway to it at 90, so an edit
	// takes hold at once instead of waiting out a long beat at the old
	// tempo (up to 2 s at 30 bpm).
	if spb != m.spb {
		m.toNext *= spb / m.spb
		m.spb = spb
	}
	if r := m.phaseReq.Load(); r != m.seenPhase {
		m.seenPhase = r
		m.toNext = m.spb
	}
	return true
}

// barPos is the bar position of the next beat to sound. Audio thread only.
func (m *metroClock) barPos() uint64 {
	per := uint64(m.perBar.Load())
	if per == 0 {
		per = 4
	}
	return m.beat % per
}

// publish packs the end-of-block state into pub. Audio thread only.
// toNext is ≥ 0 here (the beat loop only exits once the next beat lies past
// this block) and below 2^24 for any tempo in range.
func (m *metroClock) publish() {
	toNext := uint64(m.toNext)
	if toNext > 0xffffff {
		toNext = 0xffffff
	}
	m.pub.Store(m.beat<<32 | (m.barPos()&0xff)<<24 | toNext)
}
