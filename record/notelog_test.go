package record

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// smfTrack checks the header of an encodeSMF result and returns the track
// body. Format 0, one track, 480 ticks per quarter is the contract the
// song player's parser (audio/source/smf.go) and DAWs rely on.
func smfTrack(t *testing.T, b []byte) []byte {
	t.Helper()
	if len(b) < 22 || string(b[:4]) != "MThd" || string(b[14:18]) != "MTrk" {
		t.Fatalf("not an SMF: % x", b[:min(len(b), 22)])
	}
	if l := binary.BigEndian.Uint32(b[4:]); l != 6 {
		t.Fatalf("MThd length %d, want 6", l)
	}
	if f, n, d := binary.BigEndian.Uint16(b[8:]), binary.BigEndian.Uint16(b[10:]), binary.BigEndian.Uint16(b[12:]); f != 0 || n != 1 || d != smfDivision {
		t.Fatalf("format %d tracks %d division %d, want 0 1 %d", f, n, d, smfDivision)
	}
	trk := b[22:]
	if l := binary.BigEndian.Uint32(b[18:]); int(l) != len(trk) {
		t.Fatalf("MTrk length %d, body is %d bytes", l, len(trk))
	}
	return trk
}

// TestAppendVLQ pins the variable-length encoding against the examples in
// the SMF spec.
func TestAppendVLQ(t *testing.T) {
	cases := []struct {
		v    uint64
		want []byte
	}{
		{0, []byte{0x00}},
		{0x40, []byte{0x40}},
		{0x7F, []byte{0x7F}},
		{0x80, []byte{0x81, 0x00}},
		{0x2000, []byte{0xC0, 0x00}},
		{0x3FFF, []byte{0xFF, 0x7F}},
		{0x4000, []byte{0x81, 0x80, 0x00}},
		{0x0FFFFFFF, []byte{0xFF, 0xFF, 0xFF, 0x7F}},
	}
	for _, c := range cases {
		if got := appendVLQ(nil, c.v); !bytes.Equal(got, c.want) {
			t.Errorf("appendVLQ(%#x) = % x, want % x", c.v, got, c.want)
		}
	}
}

// TestEncodeSMFExactBytes (N-013) spells out a whole small file: the
// metas, a program, a played note, the pedal, and the clean-up at the end
// (a note and the pedal still down are lifted at the take's end, and a
// release for a note pressed before the take began is left out).
//
// At 120 BPM in 4/4 a quarter is 500 000 µs, so 480 ticks = 500 ms and one
// tick is 1.0417 ms: 250 ms → 240 ticks, 500 ms → 480.
func TestEncodeSMFExactBytes(t *testing.T) {
	info := SMFInfo{Name: "L", BPM: 120, Beats: 4, Channel: 0, Program: 5}
	evs := []logEvent{
		{at: 0, kind: logNoteOff, note: 50},                             // pressed before the take: dropped
		{at: 0, kind: logNoteOn, note: 60, vel: 100},                    // tick 0
		{at: 250 * time.Millisecond, kind: logPedal, note: 1},           // tick 240
		{at: 250 * time.Millisecond, kind: logPedal, note: 1},           // repeat: dropped
		{at: 500 * time.Millisecond, kind: logNoteOff, note: 60},        // tick 480
		{at: 500 * time.Millisecond, kind: logNoteOn, note: 64, vel: 1}, // tick 480, still down at the end
	}
	got := smfTrack(t, encodeSMF(info, evs, time.Second))
	want := []byte{
		0x00, 0xFF, 0x03, 0x01, 'L', // track name
		0x00, 0xFF, 0x51, 0x03, 0x07, 0xA1, 0x20, // tempo 500000 µs
		0x00, 0xFF, 0x58, 0x04, 4, 2, 24, 8, // 4/4, 24 clocks per click
		0x00, 0xC0, 5, // program 5
		0x00, 0x90, 60, 100, // note on
		0x81, 0x70, 0xB0, 64, 127, // +240: pedal down
		0x81, 0x70, 0x80, 60, 64, // +240: note off
		0x00, 0x90, 64, 1, // note on, held past the end
		0x83, 0x60, 0x80, 64, 64, // +480 (end, 1 s = 960): lifted
		0x00, 0xB0, 64, 0, // pedal lifted
		0x00, 0xFF, 0x2F, 0x00, // end of track
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("track:\n got % x\nwant % x", got, want)
	}
}

// TestEncodeSMFSixEight: the metronome's 6 is offered as 6/8, a click per
// eighth. The quarter is then two clicks, so at 120 clicks/min it lasts a
// second (tempo 1 000 000 µs), and the time signature says 6/8 with 12 MIDI
// clocks per click. Drums go on channel 10 (9) with the kit as program.
func TestEncodeSMFSixEight(t *testing.T) {
	info := SMFInfo{BPM: 120, Beats: 6, Channel: 9, Program: 16}
	got := smfTrack(t, encodeSMF(info, []logEvent{{at: time.Second, kind: logNoteOn, note: 36, vel: 90}}, 0))
	want := []byte{
		0x00, 0xFF, 0x51, 0x03, 0x0F, 0x42, 0x40, // tempo 1 000 000 µs (no name meta: Name empty)
		0x00, 0xFF, 0x58, 0x04, 6, 3, 12, 8, // 6/8
		0x00, 0xC9, 16, // program on channel 10
		0x83, 0x60, 0x99, 36, 90, // 1 s = one quarter = 480 ticks
		0x00, 0x89, 36, 64, // lifted at the end (end 0 < last event: the end is the last event)
		0x00, 0xFF, 0x2F, 0x00,
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("track:\n got % x\nwant % x", got, want)
	}
}

// TestEncodeSMFDefaults: no program (-1) sends no program change, and a
// tempo or meter the encoder can't use falls back to 120 BPM 4/4 rather
// than writing a file that divides by zero on playback.
func TestEncodeSMFDefaults(t *testing.T) {
	for _, info := range []SMFInfo{
		{BPM: 0, Beats: 0, Program: -1},
		{BPM: -5, Beats: 99, Program: -1},
	} {
		got := smfTrack(t, encodeSMF(info, nil, 0))
		want := []byte{
			0x00, 0xFF, 0x51, 0x03, 0x07, 0xA1, 0x20,
			0x00, 0xFF, 0x58, 0x04, 4, 2, 24, 8,
			0x00, 0xFF, 0x2F, 0x00,
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%+v:\n got % x\nwant % x", info, got, want)
		}
	}
}

// TestMidiVelocity: the synth's 0..1 maps onto 1..127; zero (a MIDI
// note-off when sent as a note-on velocity) and NaN become the softest
// note that still sounds.
func TestMidiVelocity(t *testing.T) {
	nan := 0.0
	nan = nan / nan
	cases := []struct {
		in   float64
		want uint8
	}{{0, 1}, {-1, 1}, {nan, 1}, {0.001, 1}, {0.5, 64}, {0.8, 102}, {1, 127}, {3, 127}}
	for _, c := range cases {
		if got := midiVelocity(c.in); got != c.want {
			t.Errorf("midiVelocity(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}

// TestNoteLogCaptureAndWrite runs the public path: notes and the pedal in,
// counts out, a file on disk that is a valid SMF, and O_EXCL keeping it
// from replacing an existing file.
func TestNoteLogCaptureAndWrite(t *testing.T) {
	l := NewNoteLog(SMFInfo{Name: "1 · First Steps", BPM: 100, Beats: 3, Program: 0})
	l.Note(60, 0.8, true)
	l.Note(200, 0.8, true) // out of range: ignored
	l.Pedal(true)
	l.Note(60, 0, false)
	l.Note(62, 0.5, true)
	if n := l.Notes(); n != 2 {
		t.Fatalf("Notes = %d, want 2", n)
	}

	path := filepath.Join(t.TempDir(), "take.mid")
	if err := l.WriteFile(path, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	trk := smfTrack(t, data)
	if !bytes.Contains(trk, []byte("1 · First Steps")) {
		t.Error("track name missing")
	}
	if !bytes.HasSuffix(trk, []byte{0xFF, 0x2F, 0x00}) {
		t.Errorf("track does not end with end-of-track: % x", trk[len(trk)-3:])
	}
	// 62 is still down and so is the pedal: both lifted before the end.
	if !bytes.Contains(trk, []byte{0x80, 62, 64}) || !bytes.Contains(trk, []byte{0xB0, 64, 0}) {
		t.Errorf("held note / pedal not lifted at the end: % x", trk)
	}

	err = l.WriteFile(path, time.Second)
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second WriteFile over the same path: err = %v, want ErrExist", err)
	}
}

// TestNoteLogIsBounded: past maxLogEvents the log stops growing and counts
// what it refused, so a take left running can't exhaust memory.
func TestNoteLogIsBounded(t *testing.T) {
	l := NewNoteLog(SMFInfo{BPM: 120, Beats: 4, Program: -1})
	for i := 0; i < maxLogEvents+10; i++ {
		l.Pedal(i%2 == 0)
	}
	if d := l.Dropped(); d != 10 {
		t.Fatalf("Dropped = %d, want 10", d)
	}
	if n := len(l.events); n != maxLogEvents {
		t.Fatalf("kept %d events, want %d", n, maxLogEvents)
	}
}

// TestStartNamed (N-013): a lesson take's WAV carries its prefix, and a
// prefix that could reach outside the folder or confuse a shell is refused
// before any file is made.
func TestStartNamed(t *testing.T) {
	dir := t.TempDir()
	rec, err := StartNamed(dir, 48000, "lesson-3-mary-had-a-little-lamb")
	if err != nil {
		t.Fatal(err)
	}
	path, _ := rec.Stop()
	if base := filepath.Base(path); !strings.HasPrefix(base, "lesson-3-mary-had-a-little-lamb-") || filepath.Dir(path) != dir {
		t.Fatalf("take path %q, want lesson-3-mary-had-a-little-lamb-<stamp>.wav in %s", path, dir)
	}

	for _, bad := range []string{"", "-x", "../up", "a/b", "A", "x.y", "a b", strings.Repeat("a", maxPrefixLen+1)} {
		if _, err := StartNamed(dir, 48000, bad); err == nil {
			t.Errorf("prefix %q accepted", bad)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("refused prefixes left files behind: %d entries", len(entries))
	}
}
