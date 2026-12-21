package source

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rohanthewiz/go-daw/record"
)

// TestLessonTakeMidiRoundTrip (N-013): a lesson take's .mid, as
// record.NoteLog writes it, loads in the song player's own parser with the
// pass intact: program first, then the notes and pedal in played order on
// the take's channel, at about the times they were played, and a length
// that ends where the take (the WAV) does. The tempo is a 6/8 one, the
// case where the click is not the quarter note, so a wrong tempo meta would
// stretch every time here.
//
// The log stamps real time, so the gaps are checked within a tolerance
// rather than to the frame; the length comes from the end passed in and is
// exact to a tick.
func TestLessonTakeMidiRoundTrip(t *testing.T) {
	const rate = 48000.0
	l := record.NewNoteLog(record.SMFInfo{Name: "6 · First Chords", BPM: 90, Beats: 6, Channel: 0, Program: 4})
	l.Note(60, 0.8, true)
	l.Note(64, 0.8, true)
	time.Sleep(60 * time.Millisecond)
	l.Pedal(true)
	l.Note(60, 0, false)
	l.Note(64, 0, false)
	l.Pedal(false)

	path := filepath.Join(t.TempDir(), "take.mid")
	const end = 1500 * time.Millisecond
	if err := l.WriteFile(path, end); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := parseSMF(data, rate)
	if err != nil {
		t.Fatalf("player refused the take's .mid: %v", err)
	}

	want := []struct{ status, d1, d2 uint8 }{
		{0xC0, 4, 0},
		{0x90, 60, 102},
		{0x90, 64, 102},
		{0xB0, 64, 127},
		{0x80, 60, 64},
		{0x80, 64, 64},
		{0xB0, 64, 0},
	}
	if len(s.events) != len(want) {
		t.Fatalf("parsed %d events, want %d: %+v", len(s.events), len(want), s.events)
	}
	for i, w := range want {
		e := s.events[i]
		if e.status != w.status || e.d1 != w.d1 || e.d2 != w.d2 {
			t.Errorf("event %d = %02x %d %d, want %02x %d %d", i, e.status, e.d1, e.d2, w.status, w.d1, w.d2)
		}
	}

	// The pedal went down after a 60 ms sleep: at least that late, and not
	// absurdly later (a slow CI box gets half a second of slack).
	gap := float64(s.events[3].at-s.events[1].at) / rate
	if gap < 0.055 || gap > 0.6 {
		t.Errorf("pedal %.3f s after the first note, want about 0.06 s", gap)
	}

	// 1.5 s at 90 clicks/min in 6/8: a quarter is two clicks, 1.333 s, so
	// the end is 540 ticks. Back to frames that is 72000, give or take the
	// tick's rounding (2.8 ms = 133 frames at most).
	if d := int64(s.length) - int64(end.Seconds()*rate); d < -140 || d > 140 {
		t.Errorf("song length %d frames, want %d (the take's end) within a tick", s.length, int64(end.Seconds()*rate))
	}
}
