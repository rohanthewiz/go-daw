package source

import (
	"math"
	"sync"
	"sync/atomic"

	"github.com/rohanthewiz/go-daw/dsp"
)

// PolySynth is a polyphonic additive synth driven by note-on/off events
// from the web UI (virtual piano). Its timbre comes from a preset table
// (synthpresets.go: piano by default, plus organ, pad, bell, …); each voice
// latches its preset at note-on. It follows the project's realtime contract:
// the audio thread never allocates, locks, or logs, so all note events travel
// through a fixed-size lock-free ring — HTTP handlers produce, Read consumes.
//
//	control plane (HTTP)             audio thread (Read)
//	NoteOn/NoteOff --mu--> ring[] --atomics--> drain -> voice pool -> mix
//
// The producer side is serialized with a mutex because multiple HTTP requests
// can land concurrently; that lock is never touched by the audio thread, so
// the realtime guarantee holds. Publication is safe because the slot value is
// stored before the tail index is advanced (both atomically), so the consumer
// can never observe an unwritten slot.
const (
	synthVoices   = 16  // fixed pool; 17th simultaneous note steals the oldest voice
	synthRingSize = 128 // power of two so index wrap is a cheap mask
	synthRingMask = synthRingSize - 1

	// synthEvPedal flags a sustain-pedal event on the ring; bit 0 carries the
	// pedal state (1 = down). Bit 9 is free in packNote's layout (notes use
	// bits 0..8 and 16..31), so pedal events ride the same ring as notes and
	// ordering between "lift keys" and "lift pedal" is preserved.
	synthEvPedal = 1 << 9

	// synthEvPreset flags a timbre-preset change; the low byte carries the
	// preset index. Riding the ring (rather than a bare atomic the audio
	// thread polls) keeps it ordered with notes: "switch to organ, then play
	// C" can never sound the C with the old preset.
	synthEvPreset = 1 << 10
)

// Voice envelope states. A piano has no sustain segment: the note decays
// while held, and note-off only switches to a faster release curve.
const (
	voiceIdle = iota
	voiceAttack
	voiceDecay
	voiceRelease
)

type voice struct {
	state  int
	note   int
	preset int  // index into synthPresets this voice was struck with
	held   bool // true until note-off; lets release target only held voices
	// sustained marks a key released while the pedal was down: the release is
	// deferred until pedal-up, and the note keeps its natural decay meanwhile —
	// exactly what a damper pedal does on a real piano.
	sustained bool

	// Additive partials. Each partial owns its phase accumulator because
	// presets may use inharmonic ratios (bell, detuned pad pairs): deriving
	// partial k as sin(k·phase) from one shared phase only works for integer
	// ratios, and wrapping a shared phase at 1 would put a discontinuity in
	// every non-integer partial once per cycle. Phases survive across blocks
	// and across re-strikes/steals, so a voice never restarts mid-waveform.
	n     int                       // partials in use: the preset's count, cut at Nyquist
	phase [synthMaxPartials]float64 // 0..1 cycle position per partial, at the start of the next block
	inc   [synthMaxPartials]float64 // phase increment per sample (ratio·freq / sampleRate)
	amp   [synthMaxPartials]float64 // normalized partial amplitude, latched from the preset
	pEnv  [synthMaxPartials]float64 // per-partial brightness envelope 0..1 (see partialDef.damp)
	pCoef [synthMaxPartials]float64 // per-sample multiplier for pEnv; 1 = undamped

	// Phasor oscillators. Rather than one math.Sin per partial per sample,
	// each partial is a unit vector (cos θ, sin θ) rotated by a fixed angle
	// ω = 2π·inc every sample — one complex multiply (4 mul, 2 add):
	//
	//	sin(θ+ω) = sin θ·cos ω + cos θ·sin ω
	//	cos(θ+ω) = cos θ·cos ω − sin θ·sin ω
	//
	// Unlike a Chebyshev/sin(k·θ) recursion this works for any ratio, so
	// bell's inharmonic modes and the pad's detuned pairs cost the same as
	// harmonics, and unlike a wavetable there is no table to build per
	// preset and no interpolation error.
	//
	// A rotation recurrence accumulates rounding: magnitude and angle drift
	// by ~1 ulp per step. Instead of renormalizing, Read reseeds (pc, ps)
	// from the phase accumulator with an exact Sincos at the start of every
	// block and advances phase by inc·frames at the end, so phase stays the
	// single source of truth and drift can never span more than one block
	// (~256·1e-16, far below float32 output resolution) however long a pad
	// is held.
	pc, ps     [synthMaxPartials]float64 // running cos/sin of the partial's phase, valid within a block
	rotC, rotS [synthMaxPartials]float64 // cos ω, sin ω of the per-sample step; latched at note-on with inc

	env    float64 // current envelope level 0..1
	vel    float64 // strike velocity 0..1, scales amplitude
	gl, gr float64 // per-voice constant-power pan gains (low notes lean left)

	// Envelope coefficients are per voice, latched from the preset at
	// note-on: a preset change only affects notes struck afterwards (like a
	// program change on a hardware synth), so a sounding note never changes
	// character mid-ring.
	attackStep  float64 // linear attack increment per sample
	decayCoef   float64 // exponential approach to sustain; high notes decay faster when key-tracked
	sustain     float64 // level the decay settles at while held (0 = percussive)
	releaseCoef float64 // exponential release after note-off
	age         uint64  // monotonic note-on counter for oldest-voice stealing
}

type PolySynth struct {
	LevelDB *dsp.ParamCell // overall output level in dBFS

	// Note-event ring. Events are packed into uint64s (see packNote) so a
	// slot can be stored with a single atomic write — no per-slot locking.
	mu   sync.Mutex // producers only; audio thread never acquires it
	ring [synthRingSize]atomic.Uint64
	head atomic.Uint64 // consumer (audio thread) read index
	tail atomic.Uint64 // producer write index

	// preset mirrors the last requested timbre preset for snapshots/UI —
	// display state only. The authoritative copy is curPreset, which the
	// audio thread updates when it drains the matching ring event, so the
	// two can disagree for at most one block.
	preset atomic.Int32

	voices    [synthVoices]voice
	ageCtr    uint64 // audio-thread only
	pedalDown bool   // audio-thread only; current damper-pedal state
	curPreset int    // audio-thread only; preset latched by the next note-on

	sampleRate float64
}

// NewPolySynth allocates the whole voice pool up front so Read never allocates.
// It starts on preset 0 (piano); see SetPreset. Envelope coefficients are no
// longer fixed here because they now come from the preset each voice latches.
func NewPolySynth(sampleRate, levelDB float64) *PolySynth {
	p := &PolySynth{
		LevelDB:    dsp.NewParam(levelDB),
		sampleRate: sampleRate,
	}
	return p
}

// expCoef returns the per-sample multiplier c such that c^(t·sr) = 10^-3,
// i.e. an exponential segment that falls 60 dB in t seconds.
func expCoef(t, sampleRate float64) float64 {
	return math.Pow(10, -3/(t*sampleRate))
}

// packNote encodes an event in one uint64: note in bits 0..7, on-flag in
// bit 8, velocity as 16-bit fixed point in bits 16..31.
func packNote(note int, on bool, vel float64) uint64 {
	v := uint64(note) & 0xFF
	if on {
		v |= 1 << 8
	}
	v |= uint64(math.Round(clamp01(vel)*65535)) << 16
	return v
}

func unpackNote(ev uint64) (note int, on bool, vel float64) {
	return int(ev & 0xFF), ev&(1<<8) != 0, float64((ev>>16)&0xFFFF) / 65535
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// NoteOn queues a note-on (MIDI note number, velocity 0..1). Control plane.
func (p *PolySynth) NoteOn(note int, vel float64) { p.push(packNote(note, true, vel)) }

// NoteOff queues a note-off. Control plane.
func (p *PolySynth) NoteOff(note int) { p.push(packNote(note, false, 0)) }

// Sustain queues a sustain-pedal change (down = pedal pressed). Control plane.
// Implements Sustainer.
func (p *PolySynth) Sustain(down bool) {
	var ev uint64 = synthEvPedal
	if down {
		ev |= 1
	}
	p.push(ev)
}

// SetPreset queues a timbre change (index into SynthPresetNames). Control
// plane. Out-of-range indices are ignored rather than clamped: an unknown
// index most likely comes from a scene saved by a newer build, and keeping
// the current sound beats guessing a neighbour. Only notes struck after the
// change use the new preset.
func (p *PolySynth) SetPreset(i int) {
	if i < 0 || i >= len(synthPresets) {
		return
	}
	p.preset.Store(int32(i))
	p.push(uint64(i)&0xFF | synthEvPreset)
}

// Preset reports the last requested timbre preset (for snapshots/UI).
func (p *PolySynth) Preset() int { return int(p.preset.Load()) }

func (p *PolySynth) push(ev uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.tail.Load()
	if t-p.head.Load() >= synthRingSize {
		// Ring full (would need 128 events inside one ~5 ms block). Dropping
		// is the correct failure mode: blocking would stall an HTTP handler,
		// and a lost keypress is preferable to a stalled control plane.
		return
	}
	p.ring[t&synthRingMask].Store(ev)
	p.tail.Store(t + 1) // publish after the slot is written
}

// midiToFreq converts a MIDI note number to Hz (A4 = 69 = 440 Hz).
func midiToFreq(note int) float64 {
	return 440 * math.Pow(2, float64(note-69)/12)
}

// drainEvents applies all queued note events to the voice pool. Audio thread.
// Runs once per block, so key latency is bounded by one block (~5 ms) plus
// device latency — indistinguishable from immediate for a virtual keyboard.
func (p *PolySynth) drainEvents() {
	h := p.head.Load()
	t := p.tail.Load()
	for ; h < t; h++ {
		ev := p.ring[h&synthRingMask].Load()
		if ev&synthEvPedal != 0 {
			p.setPedal(ev&1 != 0)
			continue
		}
		if ev&synthEvPreset != 0 {
			// Index was range-checked by SetPreset before it was queued.
			p.curPreset = int(ev & 0xFF)
			continue
		}
		note, on, vel := unpackNote(ev)
		if on {
			p.noteOnVoice(note, vel)
		} else {
			p.noteOffVoice(note)
		}
	}
	p.head.Store(h)
}

func (p *PolySynth) noteOnVoice(note int, vel float64) {
	pre := &synthPresets[p.curPreset]

	// Prefer re-striking a voice already sounding this note (avoids the same
	// pitch piling up on two voices), then a free voice, then steal the oldest.
	//
	// Re-strike only reuses a voice of the *same* preset. A voice of another
	// preset would have its partial mix swapped under a nonzero envelope —
	// a waveform discontinuity, i.e. a click — so instead it is released to
	// ring out in its own timbre while the new strike takes a fresh voice.
	var v *voice
	for i := range p.voices {
		pv := &p.voices[i]
		if pv.state == voiceIdle || pv.note != note {
			continue
		}
		if pv.preset == p.curPreset {
			v = pv
			break
		}
		pv.held = false
		pv.sustained = false
		pv.state = voiceRelease
	}
	if v == nil {
		for i := range p.voices {
			if p.voices[i].state == voiceIdle {
				v = &p.voices[i]
				break
			}
		}
	}
	if v == nil {
		oldest := 0
		for i := range p.voices {
			if p.voices[i].age < p.voices[oldest].age {
				oldest = i
			}
		}
		v = &p.voices[oldest]
	}

	if vel <= 0 {
		vel = 0.8
	}
	fresh := v.state == voiceIdle
	oldN := v.n
	v.note = note
	v.held = true
	v.sustained = false // re-struck or stolen voice is key-held again, not pedal-held
	v.vel = vel
	v.preset = p.curPreset
	// Attack ramps from the voice's *current* envelope, so re-strikes and
	// stolen voices glide up instead of snapping to zero (click-free).
	v.state = voiceAttack
	p.ageCtr++
	v.age = p.ageCtr

	// Key tracking: decay times are authored for C2 (MIDI 36) and halve
	// every two octaves — roughly 8 s at the bottom of the keyboard for the
	// piano, so high notes ring shorter just like real strings. The 1/16
	// floor is the original piano's 0.5 s floor generalized per preset.
	kt := 1.0
	if pre.keyTrack {
		kt = math.Pow(0.5, float64(note-36)/24)
	}
	decaySecs := pre.decay * kt
	if floor := pre.decay / 16; decaySecs < floor {
		decaySecs = floor
	}
	v.attackStep = 1 / (pre.attack * p.sampleRate)
	v.decayCoef = expCoef(decaySecs, p.sampleRate)
	v.sustain = pre.sustain
	v.releaseCoef = expCoef(pre.release, p.sampleRate)

	// Latch the partials, cutting any that would land above 0.45·sr. A sine
	// past Nyquist doesn't vanish, it folds back as an unrelated (often
	// inharmonic, always unmusical) lower tone; the 10% margin also drops
	// near-Nyquist partials, which are above hearing at 44.1/48 kHz anyway.
	// Ratios are ascending (TestSynthPresetTable), so the first partial over
	// the limit ends the list.
	freq := midiToFreq(note)
	limit := 0.45 * p.sampleRate
	n := 0
	for k := 0; k < pre.n; k++ {
		f := pre.ratio[k] * freq
		if f >= limit {
			break
		}
		v.inc[k] = f / p.sampleRate
		// Step rotation for the phasor (see voice.pc). Computed here, not per
		// block, because inc only changes at note-on.
		v.rotS[k], v.rotC[k] = math.Sincos(2 * math.Pi * v.inc[k])
		v.amp[k] = pre.amp[k]
		v.pCoef[k] = 1
		if pre.damp[k] > 0 {
			v.pCoef[k] = expCoef(pre.damp[k]*kt, p.sampleRate)
		}
		n = k + 1
	}
	v.n = n

	// Per-partial brightness. A fresh voice starts fully bright (its
	// envelope is at 0, so nothing can click). A re-struck/stolen voice keeps
	// its partially damped levels and the attack ramps them back up (see
	// Read); partials it wasn't using before start from 0 so they fade in
	// rather than appearing at full amplitude under a sounding envelope.
	if fresh {
		for k := 0; k < n; k++ {
			v.pEnv[k] = 1
		}
	} else {
		for k := oldN; k < n; k++ {
			v.pEnv[k] = 0
		}
	}

	// Slight constant-power stereo spread by pitch: low keys left, high keys
	// right, like sitting at the instrument. ±0.4 keeps everything centered
	// enough that the channel's own pan control remains the dominant knob.
	pan := clampF((float64(note)-64)/64*0.4, -0.4, 0.4)
	v.gl = math.Sqrt(0.5 * (1 - pan))
	v.gr = math.Sqrt(0.5 * (1 + pan))
}

func (p *PolySynth) noteOffVoice(note int) {
	for i := range p.voices {
		if p.voices[i].held && p.voices[i].note == note {
			p.voices[i].held = false
			if p.pedalDown {
				// Damper lifted from the string only when the pedal releases;
				// meanwhile the voice stays in its current (attack/decay)
				// state, ringing at the natural decay rate.
				p.voices[i].sustained = true
			} else {
				p.voices[i].state = voiceRelease
			}
		}
	}
}

// setPedal applies a pedal state change to the voice pool. Audio thread.
func (p *PolySynth) setPedal(down bool) {
	p.pedalDown = down
	if down {
		return
	}
	// Pedal up: every note whose key was already released now gets its
	// deferred release. Held keys are untouched — they release on key-up.
	for i := range p.voices {
		if p.voices[i].sustained {
			p.voices[i].sustained = false
			p.voices[i].state = voiceRelease
		}
	}
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Read synthesizes one block. Audio thread — no allocation, locks, or logging.
func (p *PolySynth) Read(l, r []float32) int {
	p.drainEvents()

	for i := range l {
		l[i], r[i] = 0, 0
	}

	lvl := dsp.DBToLin(p.LevelDB.Get())

	for vi := range p.voices {
		v := &p.voices[vi]
		if v.state == voiceIdle {
			continue
		}

		// Seed the phasors from the authoritative phases (see voice.pc).
		// One Sincos per partial per block instead of per sample: 1/256 of
		// the old trig cost at the default block size.
		n := v.n
		for k := 0; k < n; k++ {
			v.ps[k], v.pc[k] = math.Sincos(2 * math.Pi * v.phase[k])
		}
		// rendered counts the frames this voice actually produced, so the
		// phase advance below matches what was heard even if the voice
		// parks mid-block.
		rendered := len(l)

		for i := range l {
			switch v.state {
			case voiceAttack:
				v.env += v.attackStep
				if v.env >= 1 {
					v.env = 1
					v.state = voiceDecay
				}
			case voiceDecay:
				// Exponential approach to the sustain level. With sustain 0
				// this reduces exactly to the original piano decay
				// (env *= coef); with sustain 1 (organ) it holds at full.
				v.env = v.sustain + (v.env-v.sustain)*v.decayCoef
			case voiceRelease:
				v.env *= v.releaseCoef
			}
			// Below -80 dB the voice is done: park it. Attack is exempt —
			// a slow swell (the pad's 350 ms) starts with steps smaller than
			// the threshold, and checking it there would park the voice on
			// its very first sample.
			if v.state != voiceAttack && v.env < 1e-4 {
				v.state = voiceIdle
				v.env = 0
				rendered = i
				break
			}

			// Additive sum over the latched partials. During attack each
			// partial's brightness ramps back toward 1 at the attack rate
			// (a re-strike re-excites the damped overtones); afterwards it
			// decays at its own rate, which is 1 (no change) for undamped
			// partials.
			attacking := v.state == voiceAttack
			var s float64
			for k := 0; k < n; k++ {
				sn, cs := v.ps[k], v.pc[k]
				s += v.amp[k] * v.pEnv[k] * sn
				if attacking {
					v.pEnv[k] = math.Min(1, v.pEnv[k]+v.attackStep)
				} else {
					v.pEnv[k] *= v.pCoef[k]
				}
				// Rotate the phasor one sample forward (angle-addition
				// identities above voice.pc).
				v.ps[k] = sn*v.rotC[k] + cs*v.rotS[k]
				v.pc[k] = cs*v.rotC[k] - sn*v.rotS[k]
			}
			s *= v.env * v.vel * lvl

			l[i] += float32(s * v.gl)
			r[i] += float32(s * v.gr)
		}

		// Advance the authoritative phases by what was rendered and wrap to
		// 0..1. One multiply-and-floor per block replaces the old per-sample
		// add-and-wrap, and is if anything more exact (one rounding instead
		// of one per sample). inc < 0.45 and frames are bounded by the
		// block, so the product stays far inside float64's exact range.
		for k := 0; k < n; k++ {
			ph := v.phase[k] + v.inc[k]*float64(rendered)
			v.phase[k] = ph - math.Floor(ph)
		}
	}
	return len(l)
}

// ActiveVoices reports how many voices are sounding (for UI/status). Control
// plane reads of audio-thread state; approximate by design, so no ordering
// guarantees are needed.
func (p *PolySynth) ActiveVoices() int {
	n := 0
	for i := range p.voices {
		if p.voices[i].state != voiceIdle {
			n++
		}
	}
	return n
}

func (p *PolySynth) Name() string { return "synth" }
