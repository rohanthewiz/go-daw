package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rohanthewiz/go-daw/audio"
	"github.com/rohanthewiz/go-daw/config"
	"github.com/rohanthewiz/rweb"
)

// fakeSynth is a channel source that plays notes and has a pedal, and
// records each call. The socket handler calls it from the server's
// goroutine while the test reads, hence the lock.
type fakeSynth struct {
	mu     sync.Mutex
	events []string
}

func (f *fakeSynth) Read(l, r []float32) int { return 0 }
func (f *fakeSynth) Name() string            { return "fake-synth" }
func (f *fakeSynth) NoteOn(note int, vel float64) {
	f.record(fmt.Sprintf("on %d %.1f", note, vel))
}
func (f *fakeSynth) NoteOff(note int)  { f.record(fmt.Sprintf("off %d", note)) }
func (f *fakeSynth) Sustain(down bool) { f.record(fmt.Sprintf("pedal %v", down)) }
func (f *fakeSynth) record(e string) {
	f.mu.Lock()
	f.events = append(f.events, e)
	f.mu.Unlock()
}
func (f *fakeSynth) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.events)
}

// waitEvents polls until the synth has seen want, in order, or fails.
func (f *fakeSynth) waitEvents(t *testing.T, want []string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if slices.Equal(f.snapshot(), want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("synth events:\n got %q\nwant %q", f.snapshot(), want)
}

// fakeOsc is a source that can't play notes (an oscillator, a WAV).
type fakeOsc struct{}

func (fakeOsc) Read(l, r []float32) int { return 0 }
func (fakeOsc) Name() string            { return "osc" }

// playTestServer serves the real route table and middleware (httpServer) on
// a random loopback port, with channel 1 a fakeSynth and channel 2 an
// oscillator. Returns the synth and the server's host:port.
func playTestServer(t *testing.T) (*fakeSynth, string) {
	t.Helper()
	eng := audio.NewEngine(&config.Config{ChannelCount: 2, SampleRate: 48000, BlockSize: 256})
	syn := &fakeSynth{}
	eng.Console.Channels[0].SetSource(syn)
	eng.Console.Channels[1].SetSource(fakeOsc{})

	srv := &Server{engine: eng, hub: rweb.NewSSEHub(rweb.SSEHubOptions{})}
	ready := make(chan struct{}, 1)
	s := srv.httpServer(rweb.ServerOptions{Address: "127.0.0.1:0", ReadyChan: ready})
	go func() { _ = s.Run() }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("test server did not start")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	return syn, s.GetListenAddr()
}

func dialPlay(t *testing.T, addr string, hdr http.Header) (*rweb.WSConn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return rweb.DialWebSocket(ctx, "ws://"+addr+"/ws/play", rweb.WSDialOptions{Header: hdr})
}

func sendJSON(t *testing.T, ws *rweb.WSConn, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteMessage(rweb.TextMessage, b); err != nil {
		t.Fatalf("sending %s: %v", b, err)
	}
}

// readRefusal reads the next server message and fails unless it is a
// refusal whose text contains want.
func readRefusal(t *testing.T, ws *rweb.WSConn, want string) {
	t.Helper()
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	msg, err := ws.ReadMessage()
	if err != nil {
		t.Fatalf("waiting for refusal %q: %v", want, err)
	}
	var r playReply
	if err := json.Unmarshal(msg.Data, &r); err != nil || r.T != "err" || !strings.Contains(r.Msg, want) {
		t.Fatalf("got %s, want a refusal containing %q", msg.Data, want)
	}
}

// TestPlaySocketPlaysInOrderAndReleasesOnDrop (N-001): messages reach the
// instrument in the order sent, and when the socket ends with keys still
// down, the server lifts them, notes and pedal both. A key released before
// the drop is not released again.
func TestPlaySocketPlaysInOrderAndReleasesOnDrop(t *testing.T) {
	syn, addr := playTestServer(t)
	ws, _, err := dialPlay(t, addr, nil)
	if err != nil {
		t.Fatal(err)
	}

	sendJSON(t, ws, playMsg{T: "hello", Tab: "abc123"})
	sendJSON(t, ws, playMsg{T: "note", Ch: 1, Note: 60, On: true, Velocity: 0.8})
	sendJSON(t, ws, playMsg{T: "note", Ch: 1, Note: 64, On: true, Velocity: 0.5})
	sendJSON(t, ws, playMsg{T: "note", Ch: 1, Note: 60, On: false})
	sendJSON(t, ws, playMsg{T: "pedal", Ch: 1, Down: true})
	syn.waitEvents(t, []string{"on 60 0.8", "on 64 0.5", "off 60", "pedal true"})

	// The tab goes away with 64 and the pedal still down.
	_ = ws.Close(1000, "")
	syn.waitEvents(t, []string{"on 60 0.8", "on 64 0.5", "off 60", "pedal true", "off 64", "pedal false"})
}

// TestPlaySocketRefusals: a command the POST route would refuse is refused
// on the socket with the same message, and the socket stays usable.
func TestPlaySocketRefusals(t *testing.T) {
	syn, addr := playTestServer(t)
	ws, _, err := dialPlay(t, addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close(1000, "") })

	sendJSON(t, ws, playMsg{T: "note", Ch: 2, Note: 60, On: true})
	readRefusal(t, ws, "channel source is not a synth")
	sendJSON(t, ws, playMsg{T: "pedal", Ch: 2, Down: true})
	readRefusal(t, ws, "channel source has no sustain pedal")
	sendJSON(t, ws, playMsg{T: "note", Ch: 9, Note: 60, On: true})
	readRefusal(t, ws, "invalid channel id")
	sendJSON(t, ws, playMsg{T: "note", Ch: 1, Note: 128, On: true})
	readRefusal(t, ws, "note out of range")
	sendJSON(t, ws, playMsg{T: "chord"})
	readRefusal(t, ws, "unknown play message type")
	if err := ws.WriteMessage(rweb.TextMessage, []byte("{not json")); err != nil {
		t.Fatal(err)
	}
	readRefusal(t, ws, "invalid play message")

	// Still open, and nothing refused reached the synth.
	sendJSON(t, ws, playMsg{T: "note", Ch: 1, Note: 62, On: true, Velocity: 1})
	syn.waitEvents(t, []string{"on 62 1.0"})
}

// TestPlaySocketOrigin: a page on another site can't open the socket (it
// would play the console from any web page the user visits); the console's
// own pages, and clients that send no Origin, can.
func TestPlaySocketOrigin(t *testing.T) {
	_, addr := playTestServer(t)

	_, resp, err := dialPlay(t, addr, http.Header{"Origin": {"http://evil.example"}})
	if err == nil {
		t.Fatal("cross-origin handshake accepted")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin handshake: response %v, want 403", resp)
	}

	ws, _, err := dialPlay(t, addr, http.Header{"Origin": {"http://" + addr}})
	if err != nil {
		t.Fatalf("same-origin handshake refused: %v", err)
	}
	_ = ws.Close(1000, "")
}

// TestNotePostFallback: the POST routes the socket replaced stay, through
// the same applyNote/applyPedal, with the statuses tabs and scripts know.
func TestNotePostFallback(t *testing.T) {
	syn, addr := playTestServer(t)
	post := func(path, body string) int {
		t.Helper()
		resp, err := http.Post("http://"+addr+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	cases := []struct {
		path, body string
		want       int
	}{
		{"/api/channel/1/note", `{"note":60,"on":true,"velocity":0.5}`, 200},
		{"/api/channel/1/note", `{"note":60,"on":false}`, 200},
		{"/api/channel/1/pedal", `{"down":true}`, 200},
		{"/api/channel/2/note", `{"note":60,"on":true}`, 409},
		{"/api/channel/2/pedal", `{"down":true}`, 409},
		{"/api/channel/3/note", `{"note":60,"on":true}`, 400},
		{"/api/channel/x/note", `{"note":60,"on":true}`, 400},
		{"/api/channel/1/note", `{"note":-1,"on":true}`, 400},
	}
	for _, c := range cases {
		if got := post(c.path, c.body); got != c.want {
			t.Errorf("POST %s %s: status %d, want %d", c.path, c.body, got, c.want)
		}
	}
	syn.waitEvents(t, []string{"on 60 0.5", "off 60", "pedal true"})
}
