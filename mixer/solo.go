package mixer

import "github.com/rohanthewiz/go-daw/dsp"

// SoloBus is the console's AFL (after-fade listen) solo bus (N-033).
//
// Soloing a channel lets the operator hear that channel alone without
// touching the mix: the soloed channels' post-fader, post-pan outputs sum
// here, and while anything is soloed the *monitor* output (what the
// speakers or headphones get) plays this bus instead of the master. The
// master bus, its meter, and the recorder tap are untouched, so a solo
// never changes what goes to tape, the same as on a hardware desk. The
// engine already distinguishes the two paths: the metronome click is mixed
// into the monitor output after the recorder tap, and the solo switch sits
// at the same point.
//
//	channels ──► groups ──► master ──► recorder tap ──┬─► (master) ──┐
//	   │                                              │              ├─► monitor ─► device
//	   └─ soloed: post-fader ──► SoloBus ─► limiter ──┴─► (solo)  ───┘   (+ click)
//	                                                     crossfade while switching
//
// Switching is crossfaded over one block (~5 ms at 256/48k) in both
// directions, the same reason mutes ramp: a hard switch between two
// unrelated signals mid-waveform clicks.
//
// The bus has its own safety limiter (the master's state belongs to the
// master path): a few hot channels soloed together can sum past 0 dBFS, and
// this output goes straight to the converter.
type SoloBus struct {
	L, R    []float32
	Limiter *dsp.Compressor

	// mix is the monitor crossfade position: 0 = master, 1 = solo bus.
	// Audio-thread state.
	mix float32
}

// NewSoloBus allocates the bus for blocks up to maxBlock frames.
func NewSoloBus(sampleRate float64, maxBlock int) *SoloBus {
	return &SoloBus{
		L:       make([]float32, maxBlock),
		R:       make([]float32, maxBlock),
		Limiter: dsp.NewLimiter(sampleRate),
	}
}

// Clear zeroes the accumulators at the top of a block. Audio thread.
func (s *SoloBus) Clear(n int) {
	clear(s.L[:n])
	clear(s.R[:n])
}

// Add sums one channel's block output into the bus. Audio thread.
func (s *SoloBus) Add(l, r []float32) {
	for i := range l {
		s.L[i] += l[i]
		s.R[i] += r[i]
	}
}

// Monitor turns out (interleaved, holding the master mix) into the monitor
// signal: the master unchanged while nothing is soloed, the solo bus while
// something is, and a one-block crossfade on each change. Audio thread.
func (s *SoloBus) Monitor(out []float32, n int, active bool) {
	var target float32
	if active {
		target = 1
	}
	if target == 0 && s.mix == 0 {
		return // nothing soloed: the master is the monitor, zero cost
	}
	if s.mix == 0 {
		// Coming in from idle: the limiter's envelope is from the last
		// solo, possibly long ago, and would duck the first block for no
		// reason.
		s.Limiter.Reset()
	}

	l, r := s.L[:n], s.R[:n]
	// Channels contain their own faults, so non-finite input here takes a
	// float32 overflow in the sum; the cost of missing it would be a NaN
	// limiter envelope and a silent monitor until restart.
	if dsp.NonFinite(l, r) {
		clear(l)
		clear(r)
		s.Limiter.Reset()
	}
	s.Limiter.ProcessBlock(l, r)

	step := (target - s.mix) / float32(n)
	m := s.mix
	for i := 0; i < n; i++ {
		m += step
		out[2*i] = out[2*i]*(1-m) + l[i]*m
		out[2*i+1] = out[2*i+1]*(1-m) + r[i]*m
	}
	s.mix = target
}

// AnySolo reports whether any channel is soloed. Wait-free; the engine
// asks once per block, the UI per render.
func (c *Console) AnySolo() bool {
	for _, ch := range c.Channels {
		if ch.Solo.Load() {
			return true
		}
	}
	return false
}
