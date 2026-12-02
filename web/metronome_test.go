package web

import (
	"path/filepath"
	"testing"

	"github.com/rohanthewiz/go-daw/audio"
	"github.com/rohanthewiz/go-daw/config"
	"github.com/rohanthewiz/go-daw/store"
)

// TestMetroChanges (N-021): a metronome post pushes only what it changed,
// so a BPM edit in one tab never re-sends "on" to a tab mid-toggle.
func TestMetroChanges(t *testing.T) {
	off120 := audio.MetroState{On: false, BPM: 120, Beats: 4}
	cases := []struct {
		name   string
		before audio.MetroState
		after  audio.MetroState
		want   []ctlChange
	}{
		{"nothing changed", off120, off120, nil},
		{"turned on", off120, audio.MetroState{On: true, BPM: 120, Beats: 4},
			[]ctlChange{{T: "metro", Param: "on", V: 1}}},
		{"turned off", audio.MetroState{On: true, BPM: 120, Beats: 4}, off120,
			[]ctlChange{{T: "metro", Param: "on", V: 0}}},
		{"tempo and meter", off120, audio.MetroState{On: false, BPM: 96.5, Beats: 3},
			[]ctlChange{{T: "metro", Param: "bpm", V: 96.5}, {T: "metro", Param: "beats", V: 3}}},
	}
	for _, tc := range cases {
		got := metroChanges(tc.before, tc.after)
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: change %d is %+v, want %+v", tc.name, i, got[i], tc.want[i])
			}
		}
	}
}

// TestInitMetronome: the engine's clock starts off at the saved tempo and
// meter, and a bad saved value (a hand-edited database) falls back to the
// default instead of reaching the engine or stopping startup.
func TestInitMetronome(t *testing.T) {
	cases := []struct {
		name       string
		bpm, beats string // "" = not saved
		want       audio.MetroState
	}{
		{"defaults", "", "", audio.MetroState{BPM: 120, Beats: 4}},
		{"saved", "96", "3", audio.MetroState{BPM: 96, Beats: 3}},
		{"corrupt", "fast", "5", audio.MetroState{BPM: 120, Beats: 4}},
		{"out of range", "900", "6", audio.MetroState{BPM: 120, Beats: 6}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			for key, v := range map[string]string{"metro.bpm": tc.bpm, "metro.beats": tc.beats} {
				if v == "" {
					continue
				}
				// Straight to the store, past the validator, as a
				// hand-edited database would be.
				if err := st.SetSetting(key, v); err != nil {
					t.Fatal(err)
				}
			}
			eng := audio.NewEngine(&config.Config{ChannelCount: 1, SampleRate: 48000, BlockSize: 256})
			srv := &Server{engine: eng, store: st}
			srv.initMetronome()
			if got := eng.Metronome(); got != tc.want {
				t.Fatalf("engine metronome %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestMetroFrameCarriesTempo (N-057, N-059): while the metronome runs, the
// meter frame carries the engine's own tempo next to the beat position, so a
// count-in can project the beats after the next one and land on the bar
// line. The engine clamps the tempo, and the frame reports the clamped
// value, not the request. Off, the frame has no metronome part at all.
func TestMetroFrameCarriesTempo(t *testing.T) {
	eng := audio.NewEngine(&config.Config{ChannelCount: 1, SampleRate: 48000, BlockSize: 256})
	srv := &Server{engine: eng}

	if mi := srv.metroFrame(); mi != nil {
		t.Fatalf("metronome off: frame part %+v, want nil", mi)
	}

	eng.SetMetronome(audio.MetroState{On: true, BPM: 96.5, Beats: 3})
	mi := srv.metroFrame()
	if mi == nil {
		t.Fatal("metronome on: no frame part")
	}
	// No audio callback runs in a test, so the clock hasn't started: Next
	// stays "unknown", which tells a count-in to fall back to its own timer.
	want := metroInfo{Beat: 0, Pos: 0, Per: 3, Next: -1, BPM: 96.5}
	if *mi != want {
		t.Fatalf("frame part %+v, want %+v", *mi, want)
	}

	eng.SetMetronome(audio.MetroState{On: true, BPM: 1000, Beats: 4})
	if mi := srv.metroFrame(); mi == nil || mi.BPM != audio.MetroMaxBPM {
		t.Fatalf("clamped tempo: frame part %+v, want BPM %v", mi, audio.MetroMaxBPM)
	}
}
