package source

import (
	"math"
	"testing"

	"github.com/rohanthewiz/go-daw/dsp"
)

const (
	tRate  = 48000.0
	tBlock = 256
)

// presetIndex looks a preset up by name so tests don't hard-code table slots.
func presetIndex(t *testing.T, name string) int {
	t.Helper()
	for i, n := range SynthPresetNames() {
		if n == name {
			return i
		}
	}
	t.Fatalf("no synth preset named %q", name)
	return -1
}

// TestSynthPresetTable checks the authored table against everything the
// synth assumes about it, so a bad entry fails here instead of sounding wrong.
func TestSynthPresetTable(t *testing.T) {
	if len(synthPresetDefs) == 0 || synthPresetDefs[0].name != "piano" {
		t.Fatal("preset 0 must be the original piano: it is what old scenes (no preset field) decode to")
	}
	// The ring event carries the index in its low byte.
	if len(synthPresetDefs) > 256 {
		t.Fatalf("%d presets; the ring event can only encode 256", len(synthPresetDefs))
	}

	seen := map[string]bool{}
	for i, d := range synthPresetDefs {
		if d.name == "" || seen[d.name] {
			t.Errorf("preset %d: empty or duplicate name %q", i, d.name)
		}
		seen[d.name] = true

		if len(d.partials) == 0 || len(d.partials) > synthMaxPartials {
			t.Errorf("%s: %d partials, want 1..%d", d.name, len(d.partials), synthMaxPartials)
			continue
		}
		// The fundamental must be present so the perceived pitch is the
		// played note (see the organ's note on sub-octaves).
		if d.partials[0].ratio != 1 {
			t.Errorf("%s: first partial ratio %v, want 1 (the fundamental)", d.name, d.partials[0].ratio)
		}
		for k, p := range d.partials {
			// Strictly ascending: noteOnVoice's Nyquist cut stops at the
			// first partial over the limit, and duplicate ratios would sum
			// into one partial at a level set by their arbitrary phase offset.
			if k > 0 && p.ratio <= d.partials[k-1].ratio {
				t.Errorf("%s: partial %d ratio %v not above %v", d.name, k, p.ratio, d.partials[k-1].ratio)
			}
			if p.amp <= 0 || p.damp < 0 {
				t.Errorf("%s: partial %d amp %v damp %v", d.name, k, p.amp, p.damp)
			}
		}
		if d.attack <= 0 || d.decay <= 0 || d.release <= 0 || d.sustain < 0 || d.sustain > 1 {
			t.Errorf("%s: envelope a=%v d=%v s=%v r=%v out of range", d.name, d.attack, d.decay, d.sustain, d.release)
		}

		// Loudness normalization: every compiled preset has the piano's RMS,
		// and the worst-case per-voice peak (all partials in phase) stays
		// bounded — the headroom cost of matching RMS rather than peak.
		sp := synthPresets[i]
		var sumSq, sum float64
		for k := 0; k < sp.n; k++ {
			sumSq += sp.amp[k] * sp.amp[k]
			sum += sp.amp[k]
		}
		if rms := math.Sqrt(sumSq / 2); math.Abs(rms-pianoRefRMS) > 1e-12 {
			t.Errorf("%s: RMS %v, want %v", d.name, rms, pianoRefRMS)
		}
		if sum > 1.5 {
			t.Errorf("%s: peak bound %.3f > 1.5", d.name, sum)
		}
	}

	if got := synthPresets[0].amp[0]; math.Abs(got-0.53) > 1e-12 {
		t.Errorf("piano fundamental gain %v, want the original 0.53", got)
	}
}

// TestPianoPresetMatchesOriginalTone renders one note through the synth and
// through a transcription of the pre-preset algorithm (single shared phase,
// sin(k·ph) harmonics, fixed piano envelope) and requires the same samples.
// Preset 0 is what every existing scene plays, so it must not drift.
func TestPianoPresetMatchesOriginalTone(t *testing.T) {
	const (
		note, vel, levelDB = 60, 0.8, -12.0
		heldBlocks         = 200 // ~1.07 s: attack plus a good stretch of decay
		relBlocks          = 60  // past the 150 ms release to idle
	)
	p := NewPolySynth(tRate, levelDB)
	l, r := make([]float32, tBlock), make([]float32, tBlock)

	// Reference state, exactly as the original Read/noteOnVoice computed it.
	amp := dsp.DBToLin(levelDB)
	attackStep := 1 / (0.003 * tRate)
	releaseCoef := math.Pow(10, -3/(0.15*tRate))
	decaySecs := 8 * math.Pow(0.5, float64(note-36)/24)
	decayCoef := math.Pow(10, -3/(decaySecs*tRate))
	inc := midiToFreq(note) / tRate
	pan := clampF((float64(note)-64)/64*0.4, -0.4, 0.4)
	gl, gr := math.Sqrt(0.5*(1-pan)), math.Sqrt(0.5*(1+pan))
	state, env, phase := voiceAttack, 0.0, 0.0

	p.NoteOn(note, vel)
	for blk := range heldBlocks + relBlocks {
		if blk == heldBlocks {
			p.NoteOff(note)
			state = voiceRelease // the synth drains note-off at the block start
		}
		p.Read(l, r)
		for i := range tBlock {
			var wl, wr float32
			if state != voiceIdle {
				switch state {
				case voiceAttack:
					env += attackStep
					if env >= 1 {
						env, state = 1, voiceDecay
					}
				case voiceDecay:
					env *= decayCoef
				case voiceRelease:
					env *= releaseCoef
				}
				if env < 1e-4 {
					state, env = voiceIdle, 0
				} else {
					ph := 2 * math.Pi * phase
					s := math.Sin(ph) + 0.5*math.Sin(2*ph) + 0.25*math.Sin(3*ph) + 0.12*math.Sin(4*ph)
					s *= 0.53 * env * vel * amp
					wl, wr = float32(s*gl), float32(s*gr)
					phase += inc
					if phase >= 1 {
						phase--
					}
				}
			}
			// 1e-6 absolute against signals near 0.1: float rounding from
			// the per-partial phase accumulators and reordered products, and
			// nothing larger.
			if math.Abs(float64(l[i]-wl)) > 1e-6 || math.Abs(float64(r[i]-wr)) > 1e-6 {
				t.Fatalf("block %d sample %d: got (%v,%v), original tone (%v,%v)", blk, i, l[i], r[i], wl, wr)
			}
		}
	}
	if p.ActiveVoices() != 0 {
		t.Fatal("voice should have parked exactly when the original did")
	}
}

// TestPolySynthPhasorMatchesExactSine guards the phasor oscillator (N-046)
// where a rotation recurrence would fail: long holds and odd block sizes. It
// holds a pad note for 40 s, Reading blocks of 1…4096 frames in a cycle, and
// from 10 s on compares every sample with a direct math.Sin sum whose phases
// come straight from the frame count, frac(inc·t). Any drift carried across
// a block boundary, or a phase advance that doesn't match the frames
// rendered, would grow with time and fail here long before it was audible.
//
// The pad is chosen because it has inharmonic (detuned) partials and a
// sustain level. By 10 s its decay has reached a float64 fixed point — not
// exactly sustain: env = s + (env−s)·c stalls a few thousand ulp above s,
// where (env−s)·c rounds back to the same gap — so the reference needs no
// envelope model, only that settled level, which the test pins as constant.
func TestPolySynthPhasorMatchesExactSine(t *testing.T) {
	const (
		note, vel, levelDB = 60, 0.8, -12.0
		holdFrames         = 40 * int(tRate)
		checkFrom          = 10 * int(tRate)
	)
	pad := presetIndex(t, "pad")
	p := NewPolySynth(tRate, levelDB)
	p.SetPreset(pad)
	p.NoteOn(note, vel)

	sizes := []int{1, 7, 256, 333, 4096}
	buf := make([]float32, 2*4096)
	lvl := dsp.DBToLin(levelDB)
	pre := &synthPresets[pad]

	var v *voice        // the one sounding voice, found after the first Read
	var envHeld float64 // settled envelope level, latched at checkFrom
	frame := 0
	for b := 0; frame < holdFrames; b++ {
		size := sizes[b%len(sizes)]
		l, r := buf[:size], buf[4096:4096+size]
		p.Read(l, r)
		if v == nil {
			for i := range p.voices {
				if p.voices[i].state != voiceIdle {
					v = &p.voices[i]
				}
			}
			if v == nil || v.n != pre.n {
				t.Fatal("pad voice not sounding with all partials")
			}
		}
		if frame+size > checkFrom {
			// v.env after the block is what every sample in it used, as
			// long as it no longer moves.
			if envHeld == 0 {
				envHeld = v.env
				if math.Abs(envHeld-pre.sustain) > 1e-9 {
					t.Fatalf("env %v at %.1f s, want settled at sustain %v", envHeld, float64(frame)/tRate, pre.sustain)
				}
			}
			if v.env != envHeld {
				t.Fatalf("env moved %v → %v at %.1f s; reference assumes it settled", envHeld, v.env, float64(frame)/tRate)
			}
			for i := range size {
				tf := float64(frame + i)
				if frame+i < checkFrom {
					continue
				}
				var s float64
				for k := 0; k < v.n; k++ {
					ph := v.inc[k] * tf
					s += v.amp[k] * math.Sin(2*math.Pi*(ph-math.Floor(ph)))
				}
				s *= envHeld * vel * lvl
				wl, wr := float32(s*v.gl), float32(s*v.gr)
				// Same 1e-6 bound as the piano tone test: float32 output
				// rounding plus reordered float64 products, nothing more.
				if math.Abs(float64(l[i]-wl)) > 1e-6 || math.Abs(float64(r[i]-wr)) > 1e-6 {
					t.Fatalf("t=%.4f s (block size %d, sample %d): got (%v,%v), exact sine (%v,%v)",
						tf/tRate, size, i, l[i], r[i], wl, wr)
				}
			}
		}
		frame += size
	}
}

// TestPolySynthPresetsSound plays one note on every preset: it must make
// finite, bounded sound while held and fall silent after release.
func TestPolySynthPresetsSound(t *testing.T) {
	for i, name := range SynthPresetNames() {
		t.Run(name, func(t *testing.T) {
			p := NewPolySynth(tRate, -12)
			p.SetPreset(i)
			l, r := make([]float32, tBlock), make([]float32, tBlock)

			p.NoteOn(60, 1)
			var peak float32
			for range 94 { // ~0.5 s: through every preset's attack
				p.Read(l, r)
				for j := range l {
					if math.IsNaN(float64(l[j])) || math.IsInf(float64(l[j]), 0) {
						t.Fatalf("non-finite sample %v", l[j])
					}
				}
				peak = max(peak, blockPeak(l), blockPeak(r))
			}
			// -12 dBFS (0.25) × 1.5 peak bound × max pan gain (~0.81 at
			// note 60) ≈ 0.31; a little slack for the envelope's peak.
			if peak == 0 || peak > 0.35 {
				t.Fatalf("peak %v, want audible and ≤ 0.35", peak)
			}

			// Longest release is the pad's 0.8 s to -60 dB, ~1.07 s to the
			// -80 dB park threshold; 2.5 s leaves ample margin.
			p.NoteOff(60)
			for range 470 {
				p.Read(l, r)
			}
			if p.ActiveVoices() != 0 {
				t.Fatalf("%d voices still active after release", p.ActiveVoices())
			}
		})
	}
}

// TestPolySynthPresetLatchedAtNoteOn: a preset change applies to notes struck
// afterwards; a sounding note keeps the timbre it was struck with.
func TestPolySynthPresetLatchedAtNoteOn(t *testing.T) {
	organ, piano := presetIndex(t, "organ"), presetIndex(t, "piano")
	p := NewPolySynth(tRate, -12)
	l, r := make([]float32, tBlock), make([]float32, tBlock)

	p.SetPreset(organ)
	p.NoteOn(60, 0.8)
	p.Read(l, r)
	p.SetPreset(piano)
	p.NoteOn(64, 0.8)
	p.Read(l, r)

	if p.Preset() != piano {
		t.Fatalf("Preset() = %d, want %d", p.Preset(), piano)
	}
	got := map[int]int{}
	for _, v := range p.voices {
		if v.state != voiceIdle {
			got[v.note] = v.preset
		}
	}
	if got[60] != organ || got[64] != piano {
		t.Fatalf("voice presets %v; want note 60 → organ(%d), 64 → piano(%d)", got, organ, piano)
	}
}

// TestPolySynthSustainedPresetHolds: organ holds full level while the key is
// down, where the percussive piano has visibly decayed.
func TestPolySynthSustainedPresetHolds(t *testing.T) {
	envAfter := func(preset int) float64 {
		p := NewPolySynth(tRate, -12)
		p.SetPreset(preset)
		l, r := make([]float32, tBlock), make([]float32, tBlock)
		p.NoteOn(60, 0.8)
		for range 563 { // ~3 s held
			p.Read(l, r)
		}
		return p.voices[0].env
	}
	if e := envAfter(presetIndex(t, "organ")); e < 0.999 {
		t.Fatalf("organ envelope %v after 3 s held, want ~1 (full sustain)", e)
	}
	if e := envAfter(presetIndex(t, "piano")); e > 0.1 {
		t.Fatalf("piano envelope %v after 3 s held, want a percussive decay", e)
	}
}

// TestPolySynthSlowAttackSwells guards the park check: the pad's attack step
// is below the -80 dB idle threshold, and the original "park when env <
// 1e-4" rule would kill such a voice on its first sample.
func TestPolySynthSlowAttackSwells(t *testing.T) {
	p := NewPolySynth(tRate, -12)
	p.SetPreset(presetIndex(t, "pad"))
	l, r := make([]float32, tBlock), make([]float32, tBlock)

	p.NoteOn(60, 0.8)
	p.Read(l, r)
	if p.ActiveVoices() != 1 {
		t.Fatal("slow-attack voice parked during its attack")
	}
	early := blockPeak(l)
	for range 94 { // ~0.5 s: past the 350 ms attack
		p.Read(l, r)
	}
	if late := blockPeak(l); early == 0 || late < 10*early {
		t.Fatalf("pad should swell: first block peak %v, after 0.5 s %v", early, late)
	}
}

// TestPolySynthNyquistCut: for every preset and every MIDI note, latched
// partials sit below 0.45·sr and the first dropped one (if any) is above it.
func TestPolySynthNyquistCut(t *testing.T) {
	for i, name := range SynthPresetNames() {
		p := NewPolySynth(tRate, -12)
		p.SetPreset(i)
		p.drainEvents()
		pre := &synthPresets[i]
		for note := range 128 {
			p.noteOnVoice(note, 0.8)
			v := &p.voices[0]
			for k := 0; k < v.n; k++ {
				if v.inc[k] >= 0.45 {
					t.Fatalf("%s note %d: partial %d at %.3f·sr kept", name, note, k, v.inc[k])
				}
			}
			if v.n < pre.n && pre.ratio[v.n]*midiToFreq(note) < 0.45*tRate {
				t.Fatalf("%s note %d: partial %d below the limit was dropped", name, note, v.n)
			}
			*v = voice{} // park so the next note takes the same fresh slot
		}
	}
}

// TestPolySynthRestrikeAcrossPresets: re-striking a sounding note after a
// preset change must not swap the old voice's partials under it (a click);
// the old voice releases in its own timbre and the strike gets a new voice.
func TestPolySynthRestrikeAcrossPresets(t *testing.T) {
	piano, bell := presetIndex(t, "piano"), presetIndex(t, "bell")
	p := NewPolySynth(tRate, -12)
	l, r := make([]float32, tBlock), make([]float32, tBlock)

	p.NoteOn(60, 0.8)
	p.Read(l, r)
	p.SetPreset(bell)
	p.NoteOn(60, 0.8)
	p.Read(l, r)

	if p.ActiveVoices() != 2 {
		t.Fatalf("ActiveVoices = %d, want 2 (old releasing + new)", p.ActiveVoices())
	}
	var sawOld, sawNew bool
	for _, v := range p.voices {
		switch {
		case v.state == voiceRelease && v.preset == piano && !v.held:
			sawOld = true
		case v.state != voiceIdle && v.preset == bell && v.held:
			sawNew = true
		}
	}
	if !sawOld || !sawNew {
		t.Fatalf("want a releasing piano voice and a held bell voice; voices: %+v", p.voices[:2])
	}

	// Same preset re-strike still reuses the voice, as before presets.
	p.NoteOn(60, 0.8)
	p.Read(l, r)
	if p.ActiveVoices() != 2 {
		t.Fatalf("same-preset re-strike took a new voice: ActiveVoices = %d", p.ActiveVoices())
	}
}

// TestPolySynthSetPresetIgnoresUnknown: out-of-range indices (a scene from a
// newer build, a bad request) leave the current preset in place.
func TestPolySynthSetPresetIgnoresUnknown(t *testing.T) {
	p := NewPolySynth(tRate, -12)
	organ := presetIndex(t, "organ")
	p.SetPreset(organ)
	p.SetPreset(-1)
	p.SetPreset(len(synthPresets))
	p.drainEvents()
	if p.Preset() != organ || p.curPreset != organ {
		t.Fatalf("Preset() = %d, curPreset = %d; want both %d", p.Preset(), p.curPreset, organ)
	}
}

// TestPolySynthReadNoAllocsAllPresets extends the realtime no-allocation
// check to every preset, including the eight-partial ones.
func TestPolySynthReadNoAllocsAllPresets(t *testing.T) {
	l, r := make([]float32, tBlock), make([]float32, tBlock)
	for i, name := range SynthPresetNames() {
		p := NewPolySynth(tRate, -12)
		p.SetPreset(i)
		p.NoteOn(60, 0.8)
		p.NoteOn(64, 0.8)
		p.NoteOn(67, 0.8)
		if allocs := testing.AllocsPerRun(100, func() { p.Read(l, r) }); allocs != 0 {
			t.Fatalf("%s: Read allocated %.1f times per call, want 0", name, allocs)
		}
	}
}

// BenchmarkPolySynthFullPool measures the worst case: all 16 voices held on
// the pad (eight partials, sustained so no voice parks mid-run). rt% is the
// share of one 256-frame block's real-time budget (5.33 ms at 48 kHz).
func BenchmarkPolySynthFullPool(b *testing.B) {
	p := NewPolySynth(tRate, -12)
	for i, n := range SynthPresetNames() {
		if n == "pad" {
			p.SetPreset(i)
		}
	}
	for n := 48; n < 48+synthVoices; n++ {
		p.NoteOn(n, 0.8)
	}
	l, r := make([]float32, tBlock), make([]float32, tBlock)
	p.Read(l, r)
	b.ResetTimer()
	for b.Loop() {
		p.Read(l, r)
	}
	perBlock := float64(b.Elapsed().Nanoseconds()) / float64(b.N)
	b.ReportMetric(perBlock/(tBlock/tRate*1e9)*100, "rt%")
}
