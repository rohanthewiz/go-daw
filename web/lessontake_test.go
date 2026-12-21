package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rohanthewiz/go-daw/audio"
	"github.com/rohanthewiz/go-daw/config"
	"github.com/rohanthewiz/rweb"
)

// takeTestServer serves the real routes with two synth channels and a
// temporary recordings folder. No audio device runs, so takes hold no
// audio (0 s); what is under test is the take's life cycle and its .mid.
func takeTestServer(t *testing.T) (addr, recDir string) {
	t.Helper()
	recDir = t.TempDir()
	eng := audio.NewEngine(&config.Config{ChannelCount: 2, SampleRate: 48000, BlockSize: 256, RecordingsDir: recDir})
	eng.Console.Channels[0].SetSource(&fakeSynth{})
	eng.Console.Channels[1].SetSource(&fakeSynth{})

	srv := &Server{engine: eng, hub: rweb.NewSSEHub(rweb.SSEHubOptions{})}
	eng.SetMetronome(audio.MetroState{BPM: 120, Beats: 4})
	ready := make(chan struct{}, 1)
	s := srv.httpServer(rweb.ServerOptions{Address: "127.0.0.1:0", ReadyChan: ready})
	go func() { _ = s.Run() }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("test server did not start")
	}
	t.Cleanup(func() {
		// A test that fails mid-take leaves the recorder running; stop it
		// so its drain goroutine doesn't outlive the temp folder.
		eng.StopRecording()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	return s.GetListenAddr(), recDir
}

// postJSON posts body and returns the status and the decoded JSON answer
// (nil when the answer isn't JSON, e.g. an error's text).
func postJSON(t *testing.T, addr, path string, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post("http://"+addr+path, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func mustPost(t *testing.T, addr, path string, body any) map[string]any {
	t.Helper()
	status, out := postJSON(t, addr, path, body)
	if status != 200 {
		t.Fatalf("POST %s %v: status %d (%v)", path, body, status, out)
	}
	return out
}

// TestLessonTakeLifeCycle (N-013) walks a take through the server: start
// refusals, capture of the take's channel only, a stop with someone else's
// id doing nothing, the real stop writing the WAV and the .mid side by
// side, and a repeated stop answering stopped:false.
func TestLessonTakeLifeCycle(t *testing.T) {
	addr, recDir := takeTestServer(t)
	const lesson = "1 · First Steps"

	if status, _ := postJSON(t, addr, "/api/tutorial/take/start", map[string]any{"lesson": "../../x", "ch": 1}); status != 400 {
		t.Errorf("unknown lesson: status %d, want 400", status)
	}
	if status, _ := postJSON(t, addr, "/api/tutorial/take/start", map[string]any{"lesson": lesson, "ch": 9}); status != 400 {
		t.Errorf("bad channel: status %d, want 400", status)
	}

	started := mustPost(t, addr, "/api/tutorial/take/start", map[string]any{"lesson": lesson, "ch": 1})
	id := started["id"]
	wav, _ := started["path"].(string)
	if id == nil || !strings.HasPrefix(filepath.Base(wav), "lesson-1-first-steps-") || filepath.Dir(wav) != recDir {
		t.Fatalf("take/start = %v, want an id and recordings/lesson-1-first-steps-*.wav", started)
	}

	// One recorder: a second pass and REC are both refused while it runs.
	if status, _ := postJSON(t, addr, "/api/tutorial/take/start", map[string]any{"lesson": lesson, "ch": 1}); status != 409 {
		t.Errorf("second take/start: status %d, want 409", status)
	}
	if status, _ := postJSON(t, addr, "/api/record/start", nil); status != 409 {
		t.Errorf("record/start during a take: status %d, want 409", status)
	}

	mustPost(t, addr, "/api/channel/1/note", map[string]any{"note": 60, "on": true, "velocity": 0.8})
	mustPost(t, addr, "/api/channel/2/note", map[string]any{"note": 72, "on": true, "velocity": 0.8}) // other channel: not captured
	mustPost(t, addr, "/api/channel/1/pedal", map[string]any{"down": true})
	mustPost(t, addr, "/api/channel/1/note", map[string]any{"note": 60, "on": false})
	mustPost(t, addr, "/api/channel/1/note", map[string]any{"note": 62, "on": true, "velocity": 0.5})

	if out := mustPost(t, addr, "/api/tutorial/take/stop", map[string]any{"id": 999}); out["stopped"] != false {
		t.Fatalf("stop with a foreign id = %v, want stopped:false", out)
	}

	out := mustPost(t, addr, "/api/tutorial/take/stop", map[string]any{"id": id})
	mid, _ := out["midi"].(string)
	if out["stopped"] != true || out["path"] != wav || mid != strings.TrimSuffix(wav, ".wav")+".mid" || out["notes"] != float64(2) {
		t.Fatalf("take/stop = %v, want stopped, the WAV, its .mid sibling and 2 notes", out)
	}
	if _, err := os.Stat(wav); err != nil {
		t.Fatalf("WAV missing: %v", err)
	}
	data, err := os.ReadFile(mid)
	if err != nil {
		t.Fatalf(".mid missing: %v", err)
	}
	if string(data[:4]) != "MThd" ||
		!bytes.Contains(data, []byte(lesson)) ||
		!bytes.Contains(data, []byte{0x90, 60, 102}) || // ch 1's notes, at MIDI velocity
		!bytes.Contains(data, []byte{0x90, 62, 64}) ||
		!bytes.Contains(data, []byte{0xB0, 64, 127}) || // the pedal
		bytes.Contains(data, []byte{0x90, 72}) { // not channel 2's
		t.Fatalf(".mid content wrong: % x", data)
	}

	if out := mustPost(t, addr, "/api/tutorial/take/stop", map[string]any{"id": id}); out["stopped"] != false {
		t.Fatalf("second stop = %v, want stopped:false", out)
	}
	// The recorder is free again.
	mustPost(t, addr, "/api/record/start", nil)
	mustPost(t, addr, "/api/record/stop", nil)
}

// TestLessonTakeEmptyIsDiscarded: Start then Stop with no key played leaves
// nothing behind, so a player who keeps Rec on doesn't collect silent WAVs.
func TestLessonTakeEmptyIsDiscarded(t *testing.T) {
	addr, recDir := takeTestServer(t)
	started := mustPost(t, addr, "/api/tutorial/take/start", map[string]any{"lesson": "2 · C Major Scale", "ch": 1})
	// A note on another channel is not a played pass on this one.
	mustPost(t, addr, "/api/channel/2/note", map[string]any{"note": 60, "on": true, "velocity": 0.8})
	out := mustPost(t, addr, "/api/tutorial/take/stop", map[string]any{"id": started["id"]})
	if out["stopped"] != true || out["discarded"] != true || out["path"] != nil {
		t.Fatalf("empty take/stop = %v, want stopped and discarded", out)
	}
	entries, _ := os.ReadDir(recDir)
	if len(entries) != 0 {
		t.Fatalf("recordings after a discarded take: %d files, want none", len(entries))
	}
}

// TestRecEndsLessonTake: pressing REC during a pass ends the take like any
// other, and the pass is still kept whole: record/stop writes the .mid and
// names it, and the tab's own stop afterwards finds nothing to do.
func TestRecEndsLessonTake(t *testing.T) {
	addr, _ := takeTestServer(t)
	started := mustPost(t, addr, "/api/tutorial/take/start", map[string]any{"lesson": "1 · First Steps", "ch": 1})
	mustPost(t, addr, "/api/channel/1/note", map[string]any{"note": 60, "on": true, "velocity": 0.8})

	out := mustPost(t, addr, "/api/record/stop", nil)
	mid, _ := out["midi"].(string)
	if out["path"] != started["path"] || mid == "" {
		t.Fatalf("record/stop during a take = %v, want the take's WAV and its .mid", out)
	}
	if _, err := os.Stat(mid); err != nil {
		t.Fatalf(".mid missing after REC ended the take: %v", err)
	}
	if out := mustPost(t, addr, "/api/tutorial/take/stop", map[string]any{"id": started["id"]}); out["stopped"] != false {
		t.Fatalf("tab's stop after REC = %v, want stopped:false", out)
	}

	// A plain REC take afterwards has no .mid: it isn't a lesson take.
	mustPost(t, addr, "/api/record/start", nil)
	if out := mustPost(t, addr, "/api/record/stop", nil); out["midi"] != nil {
		t.Fatalf("plain REC take reported a .mid: %v", out)
	}
}

// TestTutRecSetting: the Rec toggle persists as "0"/"1" like Count-in.
func TestTutRecSetting(t *testing.T) {
	validate := settingValidators["tut.rec"]
	for _, ok := range []string{"0", "1"} {
		if err := validate(ok); err != nil {
			t.Errorf("tut.rec %q rejected: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "2", "true", "on"} {
		if err := validate(bad); err == nil {
			t.Errorf("tut.rec %q accepted", bad)
		}
	}
}
