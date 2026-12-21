package web

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/rweb"
)

// Play socket (N-001): piano notes and the sustain pedal travel over one
// WebSocket per tab instead of one HTTP POST per key event.
//
//	tab (app.js)                          server (playSocket, one goroutine)
//	────────────                          ──────────────────────────────────
//	open  ws://host/ws/play  ───────────► upgrade (same middleware as any GET)
//	{"t":"hello","tab":"k3j9x2"} ───────► src = k3j9x2 (for the "note" push)
//	{"t":"note","ch":3,"note":60,         applyNote ─► NoteOn ─► hub "note"
//	  "on":true,"velocity":0.8}  ───────►   held += (3,60)
//	{"t":"pedal","ch":3,"down":true} ───► applyPedal ─► Sustain   pedals += 3
//	                             ◄─────── {"t":"err","msg":"..."} only when a
//	                                      command is refused (toasted, as a
//	                                      POST's error body would be)
//	socket ends (close, network drop,  ─► every note in held gets its off,
//	  missed pongs)                        every pedal in pedals is lifted
//
// Why a socket:
//   - Latency. A POST is a full HTTP request and response on a pooled
//     connection; a socket message is one small frame on a connection that
//     is already open. Measured in headless Chrome on loopback, send to the
//     server's "note" push: POST median 0.4 ms, p90 1.6 ms; socket median
//     ≤ 0.1 ms (the timer's resolution), p90 0.9 ms. Small on one machine.
//     Over Wi-Fi to a tablet, POSTs also wait on round trips: a quick tap's
//     note-off had to wait for its note-on's response (app.js's per-key
//     chain, see Order), and HTTP/1.1 allows six connections per host, one
//     taken by the event stream, so a big chord's POSTs queued behind each
//     other. A socket sends each event as it happens.
//   - Order. One socket is one ordered stream, read by one goroutine, so a
//     note-off can never overtake its note-on. Separate POSTs could, over
//     parallel connections, so app.js chains them per key, which is what
//     made a tap's off wait a round trip.
//   - Connection state. The server knows what a tab is holding. A control
//     surface that drops off the network mid-chord used to leave those notes
//     ringing until someone pressed the same keys again; now they are
//     released when its socket ends. The server pings every few seconds
//     (playSocketOptions), so a silent drop is noticed in about ten.
//
// The POST routes stay: app.js uses them while the socket is connecting or
// reconnecting, and scripts and curl use them. Both paths go through
// applyNote/applyPedal, so validation, refusals and the "note" push are the
// same either way.
//
// No acks. A note is fire-and-forget like the POST's response was (app.js
// only read it to toast a refusal), so a refusal is the one thing sent back.
//
// Who may open it: the handshake is a GET, so loopbackHostOnly applies in
// local mode (N-039, DNS rebinding) as for every route. sameOriginWrites
// skips GETs; rweb's own handshake check takes its place, refusing with 403
// a browser handshake whose Origin host is not the request's Host, the same
// rule sameOriginWrites applies to POSTs. No Origin (a script) is allowed,
// as for POSTs.

// playSocketOptions configures /ws/play.
//
//   - Pings every 5 s with 5 s to answer: a dead peer is noticed within ~10 s
//     instead of rweb's default 40 s, and its held notes released. Browsers
//     answer pings themselves; the traffic is a few bytes per tab.
//   - A 2 s write timeout: the only writes are refusals and pings, and a
//     peer that can't take a few bytes in 2 s has stalled. The failed write
//     ends the session, which releases its notes, rather than holding the
//     reader (and the notes) for rweb's default 10 s.
//   - No compression: messages are ~60 bytes, and deflate would only add
//     time to each.
var playSocketOptions = rweb.WSOptions{
	PingInterval: 5 * time.Second,
	PongTimeout:  5 * time.Second,
	WriteTimeout: 2 * time.Second,
}

// maxPlayMessage caps one socket message. A note is ~60 bytes; rweb's
// default (10 MB) would let any client make the server buffer that much.
const maxPlayMessage = 1 << 10

// playMsg is any client-to-server message; T says which fields apply.
type playMsg struct {
	T        string  `json:"t"`        // "hello" | "note" | "pedal"
	Tab      string  `json:"tab"`      // hello: the tab's ID (X-Tab-Id's value)
	Ch       int     `json:"ch"`       // note, pedal: 1-based channel
	Note     int     `json:"note"`     // note: MIDI note 0..127
	On       bool    `json:"on"`       // note: key down
	Velocity float64 `json:"velocity"` // note: 0..1, ignored for note-off
	Down     bool    `json:"down"`     // pedal: pressed
}

// playReply is the only server-to-client message: a refused command.
type playReply struct {
	T   string `json:"t"` // "err"
	Msg string `json:"msg"`
}

// heldNote is a note a socket turned on and has not turned off yet.
type heldNote struct{ ch, note int }

// playSession is one socket's state. Owned by its handler goroutine alone,
// so nothing in it is locked.
type playSession struct {
	srv    *Server
	src    string                // tab ID from hello; "" until then
	notes  map[heldNote]struct{} // sounding notes this socket started
	pedals map[int]struct{}      // channels whose pedal this socket holds down
}

// playSocket serves one tab's socket until it ends, then releases whatever
// that tab still held.
func (srv *Server) playSocket(ws *rweb.WSConn) error {
	ws.SetMaxMessageSize(maxPlayMessage)
	p := &playSession{
		srv:    srv,
		notes:  map[heldNote]struct{}{},
		pedals: map[int]struct{}{},
	}
	defer p.releaseHeld()

	for {
		msg, err := ws.ReadMessage()
		if err != nil {
			// The peer left, stopped answering pings, or broke the
			// protocol. rweb logs only the last kind.
			return err
		}
		switch msg.Type {
		case rweb.CloseMessage:
			return nil
		case rweb.TextMessage:
		default:
			p.refuse(ws, "play socket messages are JSON text")
			continue
		}
		if reason := p.handle(msg.Data); reason != "" {
			p.refuse(ws, reason)
		}
	}
}

// handle applies one message, returning why it was refused ("" if not).
func (p *playSession) handle(data []byte) string {
	var m playMsg
	if err := json.Unmarshal(data, &m); err != nil {
		return "invalid play message: " + err.Error()
	}
	switch m.T {
	case "hello":
		// Filtered like X-Tab-Id: a malformed ID becomes "", which no tab
		// skips, rather than being relayed to every tab.
		p.src = filterTabID(m.Tab)
	case "note":
		// An off is forgotten whatever its outcome: refused means the synth
		// that held the note is gone (source swapped), and a later release
		// must not reach whatever instrument replaced it. An on is tracked
		// only once applied: a refused one never sounded.
		k := heldNote{m.Ch, m.Note}
		if !m.On {
			delete(p.notes, k)
		}
		if _, err := p.srv.applyNote(p.src, m.Ch, noteReq{Note: m.Note, On: m.On, Velocity: m.Velocity}); err != nil {
			logger.LogErr(err, "via", "play socket")
			return err.Error()
		}
		if m.On {
			p.notes[k] = struct{}{}
		}
	case "pedal":
		// Same rule as notes: an up is forgotten even if refused.
		if !m.Down {
			delete(p.pedals, m.Ch)
		}
		if _, err := p.srv.applyPedal(m.Ch, m.Down); err != nil {
			logger.LogErr(err, "via", "play socket")
			return err.Error()
		}
		if m.Down {
			p.pedals[m.Ch] = struct{}{}
		}
	default:
		return "unknown play message type: " + strconv.Quote(m.T)
	}
	return ""
}

// refuse tells the tab a command was refused. A failed write is not handled
// here: it fails the connection, and the next ReadMessage ends the session.
func (p *playSession) refuse(ws *rweb.WSConn, reason string) {
	b, err := json.Marshal(playReply{T: "err", Msg: reason})
	if err != nil {
		return
	}
	_ = ws.WriteMessage(rweb.TextMessage, b)
}

// releaseHeld lifts every note and pedal the socket left down. A tab
// releases its keys before it goes (blur, pagehide), so this normally finds
// nothing; it matters when the socket ended without a goodbye.
//
// Each release goes through applyNote/applyPedal like a played one, so the
// other tabs unlight the keys. One whose channel no longer has a synth
// (its source was swapped meanwhile) is refused there, which is right: the
// synth that held the note is gone, and its voices with it.
//
// Known edge: a release is by channel and note, like any note-off, so it
// also ends that note if another tab (or this tab's new socket, after a
// silent drop it only noticed later) is holding it on the same channel.
func (p *playSession) releaseHeld() {
	if len(p.notes) == 0 && len(p.pedals) == 0 {
		return
	}
	logger.Info("play socket ended with keys down; releasing them",
		"tab", p.src, "notes", strconv.Itoa(len(p.notes)), "pedals", strconv.Itoa(len(p.pedals)))
	for k := range p.notes {
		_, _ = p.srv.applyNote(p.src, k.ch, noteReq{Note: k.note, On: false})
	}
	for ch := range p.pedals {
		_, _ = p.srv.applyPedal(ch, false)
	}
}
