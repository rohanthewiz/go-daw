package mixer

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tinyWav is a valid 16-bit mono PCM WAV of a few silent frames: enough for
// source.LoadWav to accept, so a test can tell "refused by policy" from
// "failed to decode".
func tinyWav() []byte {
	const frames, rate = 64, 48000
	data := make([]byte, frames*2)
	b := make([]byte, 44, 44+len(data))
	copy(b[0:], "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(36+len(data)))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)     // fmt chunk size
	binary.LittleEndian.PutUint16(b[20:], 1)      // PCM
	binary.LittleEndian.PutUint16(b[22:], 1)      // mono
	binary.LittleEndian.PutUint32(b[24:], rate)   // sample rate
	binary.LittleEndian.PutUint32(b[28:], rate*2) // byte rate
	binary.LittleEndian.PutUint16(b[32:], 2)      // block align
	binary.LittleEndian.PutUint16(b[34:], 16)     // bits per sample
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(len(data)))
	return append(b, data...)
}

// TestWithin pins the containment rule's edge cases: traversal is resolved
// before comparing, the folder itself and its siblings are outside, a name
// that merely starts with ".." is inside, and an unset folder allows nothing.
func TestWithin(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "samples")
	cases := []struct {
		dir, path string
		want      bool
	}{
		{dir, filepath.Join(dir, "kick.wav"), true},
		{dir, filepath.Join(dir, "drums", "kick.wav"), true}, // nested is fine
		{dir, filepath.Join(dir, "..x.wav"), true},           // a name, not a hop
		{dir, dir, false}, // the folder itself
		{dir, filepath.Join(dir, "..", "godaw.db"), false}, // traversal
		{dir, filepath.Join(root, "samples2", "x.wav"), false},
		{dir, "/etc/passwd", false},
		{"", filepath.Join(root, "x.wav"), false}, // unset folder
		// Relative on both sides resolves against the working directory,
		// the way config dirs and UI paths actually arrive.
		{"samples", "samples/kick.wav", true},
		{"samples", "./samples/kick.wav", true},
		{"samples", "samples/../config.json", false},
		{"samples", "../samples/kick.wav", false},
	}
	for _, c := range cases {
		if got := within(c.dir, c.path); got != c.want {
			t.Errorf("within(%q, %q) = %v, want %v", c.dir, c.path, got, c.want)
		}
	}
}

// TestSetChannelSourceConfinesPaths (N-039): with Dirs set, file-backed
// sources load only from their folders. The refusal happens before any
// loader touches the path, so the policy error (not "no such file") comes
// back even for paths that don't exist, and a nil Dirs keeps bare consoles
// unrestricted.
func TestSetChannelSourceConfinesPaths(t *testing.T) {
	root := t.TempDir()
	samples := filepath.Join(root, "samples")
	if err := os.Mkdir(samples, 0o755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(samples, "in.wav")
	outside := filepath.Join(root, "out.wav")
	for _, p := range []string{inside, outside} {
		if err := os.WriteFile(p, tinyWav(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	con := NewConsole(1, 0, testRate, testBlock)
	con.Dirs = &SourceDirs{
		Wav:   []string{samples, filepath.Join(root, "recordings")},
		Banks: filepath.Join(root, "soundbanks"),
		Midi:  []string{filepath.Join(root, "midifiles"), filepath.Join(root, "recordings")},
	}
	ch := con.Channels[0]

	if err := con.SetChannelSource(ch, SourceState{Type: "wav", Path: inside}); err != nil {
		t.Fatalf("wav inside samples refused: %v", err)
	}

	refused := []SourceState{
		{Type: "wav", Path: outside},
		{Type: "wav", Path: filepath.Join(samples, "..", "out.wav")},
		{Type: "sfont", Path: filepath.Join(root, "elsewhere", "GM.sf2")},
		{Type: "midi", Path: filepath.Join(root, "elsewhere", "song.mid"), Bank: filepath.Join(root, "soundbanks", "GM.sf2")},
		// Song allowed, bank not: the bank is a file the player opens too.
		{Type: "midi", Path: filepath.Join(root, "midifiles", "song.mid"), Bank: filepath.Join(root, "elsewhere", "GM.sf2")},
	}
	for _, ss := range refused {
		err := con.SetChannelSource(ch, ss)
		if err == nil || !strings.Contains(err.Error(), "outside the allowed folders") {
			t.Errorf("%s %q (bank %q): err = %v, want an outside-the-allowed-folders refusal", ss.Type, ss.Path, ss.Bank, err)
		}
	}
	// A refused swap leaves the previous source playing.
	if got := ch.Source(); got == nil || got.Name() != "wav:"+inside {
		t.Fatalf("source after refusals = %v, want the earlier in.wav", got)
	}

	bare := NewConsole(1, 0, testRate, testBlock) // Dirs nil
	if err := bare.SetChannelSource(bare.Channels[0], SourceState{Type: "wav", Path: outside}); err != nil {
		t.Fatalf("nil Dirs should not restrict: %v", err)
	}
}

// TestSceneRecallOutsideFolderWarns: a scene saved before N-039 may name a
// WAV outside the allowed folders. Recall must not load it; it reports the
// channel silent through the usual warning instead of failing the recall.
func TestSceneRecallOutsideFolderWarns(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(root, "old.wav")
	if err := os.WriteFile(outside, tinyWav(), 0o644); err != nil {
		t.Fatal(err)
	}
	con := NewConsole(1, 0, testRate, testBlock)
	con.Dirs = &SourceDirs{Wav: []string{filepath.Join(root, "samples")}}

	scene := con.Snapshot()
	scene.Channels[0].Source = SourceState{Type: "wav", Path: outside}
	warnings, err := con.ApplySceneReport(scene)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "old.wav") {
		t.Fatalf("warnings = %q, want one naming old.wav", warnings)
	}
	if con.Channels[0].Source() != nil {
		t.Fatal("channel should be left silent")
	}
}

// TestMidiFromRecordings (N-013): a lesson take writes its .mid beside its
// WAV in recordings/, so recordings/ is a MIDI root as well as a WAV one,
// and the song folder still is. Elsewhere stays refused.
func TestMidiFromRecordings(t *testing.T) {
	root := t.TempDir()
	d := &SourceDirs{
		Banks: filepath.Join(root, "soundbanks"),
		Midi:  []string{filepath.Join(root, "midifiles"), filepath.Join(root, "recordings")},
	}
	bank := filepath.Join(root, "soundbanks", "GM.sf2")
	for _, ok := range []string{
		filepath.Join(root, "midifiles", "song.mid"),
		filepath.Join(root, "recordings", "lesson-1-first-steps-20261220-120000.mid"),
	} {
		if err := d.checkSource(SourceState{Type: "midi", Path: ok, Bank: bank}); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	bad := filepath.Join(root, "elsewhere", "x.mid")
	if err := d.checkSource(SourceState{Type: "midi", Path: bad, Bank: bank}); err == nil {
		t.Errorf("%s allowed", bad)
	}
}
