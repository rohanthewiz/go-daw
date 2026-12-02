package audio

import (
	"math"
	"testing"
)

// onset is one click as heard: the absolute frame its burst began on, and
// whether it carried the accent voicing.
type onset struct {
	frame  int
	accent bool
}

// clickRig drives a clickGen block by block over silence and keeps
// everything it rendered (left side), so onsets are read from the audio
// itself, which is what the player hears.
type clickRig struct {
	c     *clickGen
	block int
	audio []float32
}

func newClickRig(sampleRate float64, block int) *clickRig {
	return &clickRig{c: newClickGen(sampleRate), block: block}
}

// frame is the absolute frame the next block starts on.
func (r *clickRig) frame() int { return len(r.audio) }

// run renders whole blocks until at least frames more frames have passed.
func (r *clickRig) run(frames int) {
	out := make([]float32, r.block*2)
	for end := r.frame() + frames; r.frame() < end; {
		for i := range out {
			out[i] = 0
		}
		r.c.Render(out, r.block)
		for i := 0; i < r.block; i++ {
			r.audio = append(r.audio, out[2*i])
		}
	}
}

// onsets finds every burst in the rendered audio. Between bursts the output
// is exactly zero (silence in, and a finished burst mixes nothing), and a
// burst starts at phase zero, so its first sample is 0 too: a burst begins
// one frame before the first nonzero sample that follows a run of zeros.
// The accent is told by level: within its first cycle (~41 frames at the
// tick's pitch) an accent peaks near 0.45, a tick near 0.30.
func (r *clickRig) onsets() []onset {
	const quiet = 100 // zeros that separate bursts; a burst never has 2 in a row
	var got []onset
	zeros := quiet // the stream starts in silence
	for i, v := range r.audio {
		if v == 0 {
			zeros++
			continue
		}
		if zeros >= quiet {
			peak := 0.0
			for j := i; j < i+60 && j < len(r.audio); j++ {
				peak = math.Max(peak, math.Abs(float64(r.audio[j])))
			}
			got = append(got, onset{frame: i - 1, accent: peak > (clickTickAmp+clickAccentAmp)/2})
		}
		zeros = 0
	}
	return got
}

func TestMetronomeSpacingIsSampleExact(t *testing.T) {
	cases := []struct {
		name string
		sr   float64
		bpm  float64
		blk  int
	}{
		// 24000 samples per beat over 256-frame blocks: beats fall at a
		// different frame inside each block (24000/256 = 93.75 blocks).
		{"whole beat length", 48000, 120, 256},
		// 22677.165… samples per beat: each spacing is the floor or the
		// ceiling, and the k-th beat stays on the first frame at or after
		// k*spb with no accumulated drift.
		{"fractional beat length", 48000, 127, 512},
		{"odd block size", 44100, 97, 300},
		{"fastest tempo, big blocks", 48000, MetroMaxBPM, 4096},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const beats = 40
			r := newClickRig(tc.sr, tc.blk)
			r.c.metro.Set(MetroState{On: true, BPM: tc.bpm, Beats: 4})
			spb := tc.sr * 60 / tc.bpm
			r.run(int(spb*beats) + tc.blk)

			got := r.onsets()
			if len(got) < beats {
				t.Fatalf("got %d clicks over %d beats", len(got), beats)
			}
			for k, o := range got[:beats] {
				want := int(math.Ceil(float64(k) * spb))
				if o.frame != want {
					t.Fatalf("beat %d at frame %d, want %d (spb %.3f)", k, o.frame, want, spb)
				}
				if wantAccent := k%4 == 0; o.accent != wantAccent {
					t.Fatalf("beat %d accent=%v, want %v", k, o.accent, wantAccent)
				}
			}
		})
	}
}

// TestMetronomeTempoChangeKeepsPhase: a tempo change mid-beat keeps the
// fraction of the beat still to go, so the next click comes at the new
// tempo's matching point instead of finishing the old beat first.
func TestMetronomeTempoChangeKeepsPhase(t *testing.T) {
	r := newClickRig(48000, 100)                            // 100 divides both beat lengths: the change lands exactly mid-beat
	r.c.metro.Set(MetroState{On: true, BPM: 120, Beats: 4}) // 24000 samples per beat
	r.run(12000)                                            // beat 0 sounded; halfway to beat 1
	r.c.metro.Set(MetroState{On: true, BPM: 60, Beats: 4})  // 48000 samples per beat
	r.run(100000)

	got := r.onsets()
	// Half a beat to go at 60 bpm is 24000 samples after the change; then a
	// full beat at the new tempo.
	want := []int{0, 12000 + 24000, 36000 + 48000}
	if len(got) < len(want) {
		t.Fatalf("onsets %+v, want frames %v", got, want)
	}
	for i, w := range want {
		if got[i].frame != w {
			t.Fatalf("onsets %+v, want frames %v", got, want)
		}
	}
}

// TestMetronomeRephase: the next beat lands one beat after the block that
// saw the request, and the bar position carries on rather than restarting.
func TestMetronomeRephase(t *testing.T) {
	r := newClickRig(48000, 100)
	r.c.metro.Set(MetroState{On: true, BPM: 120, Beats: 4})
	r.run(30000) // beats 0 (accent) and 1; 18000 to go to beat 2
	r.c.metro.Rephase()
	r.run(30000)

	got := r.onsets()
	if len(got) != 3 || got[2].frame != 30000+24000 {
		t.Fatalf("onsets %+v, want beat 2 at frame 54000", got)
	}
	if got[2].accent {
		t.Fatal("rephase restarted the bar: beat 2 of 4 should not be accented")
	}
}

// TestMetronomeStopAndRestart: off silences the clock (the burst in flight
// rings out), and on again starts a fresh bar on the accent at once.
func TestMetronomeStopAndRestart(t *testing.T) {
	const blk = 128
	r := newClickRig(48000, blk)
	r.c.metro.Set(MetroState{On: true, BPM: 120, Beats: 3})
	r.run(30000) // beats 0 and 1
	r.c.metro.Set(MetroState{On: false, BPM: 120, Beats: 3})
	r.run(100000)
	if n := len(r.onsets()); n != 2 {
		t.Fatalf("%d clicks, want the 2 from before the stop", n)
	}
	if pos := r.c.metro.Pos(); pos.Beat != 2 {
		t.Fatalf("published beat %d after stopping, want the last run's 2", pos.Beat)
	}

	r.c.metro.Set(MetroState{On: true, BPM: 120, Beats: 3})
	if pos := r.c.metro.Pos(); pos.Beat != 0 {
		t.Fatalf("published beat %d right after restart, want 0 (no block run yet)", pos.Beat)
	}
	start := r.frame()
	r.run(blk)
	got := r.onsets()
	if len(got) != 3 || got[2].frame != start || !got[2].accent {
		t.Fatalf("onsets %+v, want an accent at frame %d on restart", got, start)
	}
}

// TestMetronomePos: the published position is the beat count, the next
// beat's bar position, and the samples left to it, as of the last block.
func TestMetronomePos(t *testing.T) {
	r := newClickRig(48000, 100)
	if pos := r.c.metro.Pos(); pos.Beat != 0 {
		t.Fatalf("fresh clock published beat %d", pos.Beat)
	}
	r.c.metro.Set(MetroState{On: true, BPM: 120, Beats: 4})
	r.run(24000 + 5000) // beats 0 and 1 sounded; beat 1 at 24000
	pos := r.c.metro.Pos()
	if pos.Beat != 2 || pos.BarPos != 2 || pos.ToNext != 24000-5000 {
		t.Fatalf("pos %+v, want {Beat:2 BarPos:2 ToNext:19000}", pos)
	}
}

// TestMetronomeClampsInput: out-of-range tempos and meters are bounded at
// Set, so the audio thread never sees a zero or runaway beat length.
func TestMetronomeClampsInput(t *testing.T) {
	var m metroClock
	m.init(48000)
	for _, tc := range []struct {
		in, want float64
	}{{0, MetroMinBPM}, {-5, MetroMinBPM}, {math.NaN(), MetroMinBPM}, {1000, MetroMaxBPM}, {90, 90}} {
		m.Set(MetroState{BPM: tc.in, Beats: 4})
		if got := m.State().BPM; got != tc.want {
			t.Errorf("Set(BPM %v) stored %v, want %v", tc.in, got, tc.want)
		}
	}
	m.Set(MetroState{BPM: 120, Beats: 0})
	if got := m.State().Beats; got != 4 {
		t.Errorf("Beats 0 stored %d, want the 4/4 fallback", got)
	}
}

// TestMetronomeOneOffClickStillWorks: count-ins trigger single clicks while
// the clock is off, at the block's first frame, and never start the clock.
func TestMetronomeOneOffClickStillWorks(t *testing.T) {
	c := newClickGen(48000)
	out := make([]float32, 256*2)
	c.Trigger(true)
	c.Render(out, 256)
	if c.remaining == 0 || out[2] == 0 {
		t.Fatal("a triggered click rendered nothing")
	}
	if c.metro.running || c.metro.beat != 0 {
		t.Fatal("a one-off click started the beat clock")
	}
}

// TestMetronomeConcurrentControl runs the audio thread's side and the
// control plane's side at once, for the race detector: every cross-thread
// field must be an atomic (go test -race fails otherwise).
func TestMetronomeConcurrentControl(t *testing.T) {
	c := newClickGen(48000)
	done := make(chan struct{})
	go func() {
		defer close(done)
		out := make([]float32, 64*2)
		for range 5000 {
			c.Render(out, 64)
		}
	}()
	for i := 0; ; i++ {
		select {
		case <-done:
			return
		default:
		}
		c.metro.Set(MetroState{On: i%7 != 0, BPM: float64(60 + i%200), Beats: 2 + i%3})
		if i%5 == 0 {
			c.metro.Rephase()
		}
		_ = c.metro.Pos()
		_ = c.metro.State()
		c.Trigger(i%2 == 0)
	}
}
