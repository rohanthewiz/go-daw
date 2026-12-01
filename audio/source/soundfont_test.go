package source

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"weak"
)

// testBank returns a real .sf2 from the repo's soundbanks folder, or skips.
// Skipping (not failing) keeps CI green on machines that haven't downloaded
// banks — the SoundFont path is exercised wherever the assets exist, which
// includes every dev machine that has actually used the feature.
func testBank(t *testing.T) string {
	t.Helper()
	const bank = "../../soundbanks/GeneralUser-GS.sf2"
	if _, err := os.Stat(bank); err != nil {
		t.Skipf("no test bank at %s; skipping SoundFont tests", bank)
	}
	return bank
}

func TestSFSynthNoteLifecycle(t *testing.T) {
	s, err := NewSFSynth(testBank(t), 48000, -6, 0)
	if err != nil {
		t.Fatalf("NewSFSynth: %v", err)
	}
	l, r := make([]float32, 256), make([]float32, 256)

	if s.Read(l, r) != 256 {
		t.Fatal("Read must always fill the full block")
	}
	if blockPeak(l) != 0 {
		t.Fatal("expected silence before any note-on")
	}

	s.NoteOn(60, 0.8)
	// Sample attacks can be soft; a few blocks guarantees audible level.
	var peak float32
	for range 4 {
		s.Read(l, r)
		if p := blockPeak(l); p > peak {
			peak = p
		}
	}
	if peak == 0 {
		t.Fatal("expected audio after note-on")
	}

	// After note-off plus a generous release window the output must decay
	// well below the sounding level (reverb tails mean it may not hit zero).
	s.NoteOff(60)
	for range 400 { // ~2.1 s at 256/48k
		s.Read(l, r)
	}
	s.Read(l, r)
	if tail := blockPeak(l); tail > peak/10 {
		t.Fatalf("expected released note to decay: tail %v vs peak %v", tail, peak)
	}
}

func TestSFSynthProgramChange(t *testing.T) {
	s, err := NewSFSynth(testBank(t), 48000, -6, 0)
	if err != nil {
		t.Fatalf("NewSFSynth: %v", err)
	}
	l, r := make([]float32, 256), make([]float32, 256)

	s.SetProgram(48) // String Ensemble 1
	if s.Program() != 48 {
		t.Fatalf("Program = %d, want 48", s.Program())
	}
	s.NoteOn(60, 0.8)
	for range 4 {
		s.Read(l, r)
	}
	if blockPeak(l) == 0 {
		t.Fatal("expected audio after program change + note-on")
	}
}

// TestSFSynthSustainPedal verifies CC64 reaches meltysynth: a note released
// under the pedal keeps sounding, then decays once the pedal lifts.
func TestSFSynthSustainPedal(t *testing.T) {
	s, err := NewSFSynth(testBank(t), 48000, -6, 0)
	if err != nil {
		t.Fatalf("NewSFSynth: %v", err)
	}
	l, r := make([]float32, 256), make([]float32, 256)

	s.Sustain(true)
	s.NoteOn(60, 0.8)
	var peak float32
	for range 4 {
		s.Read(l, r)
		if p := blockPeak(l); p > peak {
			peak = p
		}
	}
	s.NoteOff(60)
	// Half a second after note-off: a piano release envelope would be near
	// silent by now, so remaining level demonstrates the pedal is holding.
	for range 90 {
		s.Read(l, r)
	}
	s.Read(l, r)
	if held := blockPeak(l); held < peak/10 {
		t.Fatalf("expected pedal to sustain the note: level %v vs peak %v", held, peak)
	}

	s.Sustain(false)
	for range 400 { // ~2.1 s release window, matching the lifecycle test
		s.Read(l, r)
	}
	s.Read(l, r)
	if tail := blockPeak(l); tail > peak/10 {
		t.Fatalf("expected decay after pedal up: tail %v vs peak %v", tail, peak)
	}
}

// TestSFSynthDrumsToggle verifies percussion routing: with drums on, notes hit
// the GM percussion channel and still produce audio, and the mirror state is
// captured for scenes/UI.
func TestSFSynthDrumsToggle(t *testing.T) {
	s, err := NewSFSynth(testBank(t), 48000, -6, 0)
	if err != nil {
		t.Fatalf("NewSFSynth: %v", err)
	}
	l, r := make([]float32, 256), make([]float32, 256)

	s.SetDrums(true)
	if !s.Drums() {
		t.Fatal("Drums() should mirror SetDrums(true)")
	}
	s.NoteOn(38, 0.9) // GM acoustic snare
	var peak float32
	for range 8 {
		s.Read(l, r)
		if p := blockPeak(l); p > peak {
			peak = p
		}
	}
	if peak == 0 {
		t.Fatal("expected audio from the percussion channel")
	}
}

// TestSFSynthDrumKitChange verifies kit selection: a channel-9 program change
// drains through the ring, the mirror state is captured for scenes/UI, and
// drum notes still sound on the new kit (a kit the bank lacks falls back to
// the default preset rather than going silent, so audio is guaranteed).
func TestSFSynthDrumKitChange(t *testing.T) {
	s, err := NewSFSynth(testBank(t), 48000, -6, 0)
	if err != nil {
		t.Fatalf("NewSFSynth: %v", err)
	}
	l, r := make([]float32, 256), make([]float32, 256)

	s.SetDrums(true)
	s.SetDrumKit(40) // GS Brush kit
	if s.DrumKit() != 40 {
		t.Fatalf("DrumKit = %d, want 40", s.DrumKit())
	}
	s.SetDrumKit(-1) // out of range must be ignored, not clamped
	s.SetDrumKit(128)
	if s.DrumKit() != 40 {
		t.Fatalf("DrumKit = %d after out-of-range sets, want 40", s.DrumKit())
	}

	s.NoteOn(38, 0.9) // GM acoustic snare
	var peak float32
	for range 8 {
		s.Read(l, r)
		if p := blockPeak(l); p > peak {
			peak = p
		}
	}
	if peak == 0 {
		t.Fatal("expected audio from the percussion channel after kit change")
	}
}

// TestBankDrumKits checks the percussion preset listing that drives the kit
// dropdown. The assertions are bank-agnostic (any GM-compliant .sf2 must carry
// a Standard kit at program 0 in bank 128) so the test holds for whichever bank
// the developer has downloaded.
func TestBankDrumKits(t *testing.T) {
	kits, err := BankDrumKits(testBank(t))
	if err != nil {
		t.Fatalf("BankDrumKits: %v", err)
	}
	if len(kits) == 0 {
		t.Fatal("expected at least one percussion preset in a GM bank")
	}
	if kits[0].Program != 0 {
		t.Errorf("first kit program = %d, want 0 (Standard); list should be program-ordered", kits[0].Program)
	}
	prev := -1
	for _, k := range kits {
		if k.Program <= prev {
			t.Fatalf("kits not sorted ascending: %d after %d", k.Program, prev)
		}
		prev = k.Program
		if k.Name == "" || k.Name != strings.TrimSpace(k.Name) {
			t.Errorf("kit %d name %q should be non-empty and trimmed", k.Program, k.Name)
		}
	}

	// Every listed program must be selectable — the whole point of reading the
	// bank rather than guessing from the GS table.
	s, err := NewSFSynth(testBank(t), 48000, -6, 0)
	if err != nil {
		t.Fatalf("NewSFSynth: %v", err)
	}
	l, r := make([]float32, 256), make([]float32, 256)
	s.SetDrums(true)
	for _, k := range kits {
		s.SetDrumKit(k.Program)
		if s.DrumKit() != k.Program {
			t.Fatalf("DrumKit = %d, want %d", s.DrumKit(), k.Program)
		}
		s.NoteOn(38, 0.9) // acoustic snare — present in every GM kit
		var peak float32
		for range 8 {
			s.Read(l, r)
			if p := blockPeak(l); p > peak {
				peak = p
			}
		}
		if peak == 0 {
			t.Errorf("kit %d (%s) produced silence", k.Program, k.Name)
		}
		s.NoteOff(38)
	}
}

// TestBankDrumKitsMissing verifies the error path the UI relies on to fall back
// to the GS table rather than rendering an empty dropdown.
func TestBankDrumKitsMissing(t *testing.T) {
	if _, err := BankDrumKits(filepath.Join(t.TempDir(), "nope.sf2")); err == nil {
		t.Fatal("expected an error for a nonexistent bank")
	}
}

// TestSFSynthReadNoAllocs enforces the realtime contract on the meltysynth
// path exactly as TestPolySynthReadNoAllocs does for the additive synth.
// Pedal and drums events ride along so their drain paths are covered too.
func TestSFSynthReadNoAllocs(t *testing.T) {
	s, err := NewSFSynth(testBank(t), 48000, -6, 0)
	if err != nil {
		t.Fatalf("NewSFSynth: %v", err)
	}
	l, r := make([]float32, 256), make([]float32, 256)
	s.NoteOn(60, 0.8)
	s.NoteOn(64, 0.8)
	s.NoteOn(67, 0.8)
	s.Sustain(true)

	if allocs := testing.AllocsPerRun(100, func() {
		s.SetDrums(false)
		s.SetDrumKit(8)
		s.Read(l, r)
	}); allocs != 0 {
		t.Fatalf("Read allocated %.1f times per call, want 0", allocs)
	}
}

// TestSFSynthBankCache verifies two synths on the same bank share one parsed
// SoundFont — the property that keeps N channels from holding N copies of a
// 100+ MB sample set.
func TestSFSynthBankCache(t *testing.T) {
	bank := testBank(t)
	a, err := NewSFSynth(bank, 48000, -6, 0)
	if err != nil {
		t.Fatalf("NewSFSynth: %v", err)
	}
	b, err := NewSFSynth(bank, 48000, -6, 24)
	if err != nil {
		t.Fatalf("NewSFSynth: %v", err)
	}
	if a.synth.SoundFont != b.synth.SoundFont {
		t.Fatal("expected both synths to share the cached SoundFont instance")
	}
}

// TestBankCacheReleasesUnusedBanks (N-048): the cache must not keep a bank
// alive on its own. While a synth plays it, every lookup (and a GC) returns
// the same shared copy; once no source holds it, the GC frees it and the
// cache entry goes with it, so a 30-200 MB sample set isn't pinned for the
// life of the process after its channel moved on.
func TestBankCacheReleasesUnusedBanks(t *testing.T) {
	bank := testBank(t)
	a, err := NewSFSynth(bank, 48000, -6, 0)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	runtime.GC()
	b, err := NewSFSynth(bank, 48000, -6, 0)
	if err != nil {
		t.Fatal(err)
	}
	if a.synth.SoundFont != b.synth.SoundFont {
		t.Fatal("a bank in use was evicted by GC: two synths got separate copies")
	}

	w := weak.Make(a.synth.SoundFont)
	a, b = nil, nil
	_, _ = a, b
	deadline := time.Now().Add(5 * time.Second)
	for (w.Value() != nil || bankCached(bank)) && time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(10 * time.Millisecond) // cleanups run on their own goroutine
	}
	if w.Value() != nil {
		t.Fatal("bank still in memory with no synth holding it: the cache pins it")
	}
	if bankCached(bank) {
		t.Fatal("collected bank still has a cache entry")
	}

	// And it loads again on demand.
	c, err := NewSFSynth(bank, 48000, -6, 0)
	if err != nil || c.synth.SoundFont == nil {
		t.Fatalf("reload after eviction: %v", err)
	}
}

// TestBankFXToggle (N-015): the bank's reverb/chorus switch reaches the
// synthesizer through the ring (on the next Read, ordered with notes), is
// on by default, and the off state changes what a struck note sounds like
// once the dry note has stopped: only the effects' tail is left then.
func TestBankFXToggle(t *testing.T) {
	bank := testBank(t)
	tail := func(fx bool) float64 {
		s, err := NewSFSynth(bank, 48000, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !s.FX() || !s.synth.EnableReverbAndChorus {
			t.Fatal("bank FX should default to on")
		}
		s.SetFX(fx)
		if s.FX() != fx {
			t.Fatalf("FX() = %v right after SetFX(%v)", s.FX(), fx)
		}
		l, r := make([]float32, 256), make([]float32, 256)
		s.NoteOn(60, 1)
		for range 40 { // ~0.2 s held
			s.Read(l, r)
		}
		if s.synth.EnableReverbAndChorus != fx {
			t.Fatalf("synth flag = %v after drain, want %v", s.synth.EnableReverbAndChorus, fx)
		}
		s.NoteOff(60)
		var energy float64
		for i := range 400 { // ~2 s after release; measure the last second
			s.Read(l, r)
			if i >= 200 {
				for _, v := range l {
					energy += float64(v) * float64(v)
				}
			}
		}
		return energy
	}
	wet, dry := tail(true), tail(false)
	if !(wet > dry*4) {
		t.Fatalf("late tail energy with FX %.3g vs without %.3g: switching FX off should leave far less", wet, dry)
	}
}

// TestMidiPlayerFXToggle: the song player's switch rides its transport
// ring and defaults to on, like SFSynth's.
func TestMidiPlayerFXToggle(t *testing.T) {
	p := testMidiPlayer(t)
	if !p.FX() || !p.synth.EnableReverbAndChorus {
		t.Fatal("bank FX should default to on")
	}
	p.SetFX(false)
	l, r := make([]float32, 256), make([]float32, 256)
	p.Read(l, r)
	if p.FX() || p.synth.EnableReverbAndChorus {
		t.Fatal("FX still on after SetFX(false) drained")
	}
	p.SetFX(true)
	p.Read(l, r)
	if !p.FX() || !p.synth.EnableReverbAndChorus {
		t.Fatal("FX still off after SetFX(true) drained")
	}
}
