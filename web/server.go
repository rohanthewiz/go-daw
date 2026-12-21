// Package web serves the mixer UI and the control API over rweb, and streams
// live meter data to every open browser tab through an SSE hub.
package web

import (
	_ "embed"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rohanthewiz/go-daw/audio"
	"github.com/rohanthewiz/go-daw/audio/source"
	"github.com/rohanthewiz/go-daw/config"
	"github.com/rohanthewiz/go-daw/store"
	styl "github.com/rohanthewiz/go-styl"
	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/rweb"
	"github.com/rohanthewiz/serr"
)

//go:embed styles/main.styl
var stylSource string

//go:embed assets/app.js
var appJS string

// maxRequestBody caps request bodies server-wide. The largest legitimate one
// is a source change carrying a file path, well under 1 KB; 64 KB leaves room
// for any future command without being a memory lever.
const maxRequestBody = 64 << 10

// Server bundles the dependencies every handler needs.
type Server struct {
	cfg    *config.Config
	engine *audio.Engine
	store  *store.Store
	hub    *rweb.SSEHub
	css    string // compiled once at startup

	// pushMu serializes hub broadcasts that carry gen (ctl, stale, meters),
	// so every client queue holds them in gen order; gen counts control
	// changes pushed so far. See push.go.
	pushMu sync.Mutex
	gen    uint64

	// metroMu serializes metronome posts (metronomeHandler), which read the
	// engine's metronome state, change part of it, and push the difference.
	metroMu sync.Mutex

	// Lesson takes (N-013, lessontake.go). take is the pass being recorded,
	// nil otherwise; an atomic pointer so the note path (applyNote, every
	// key) checks it without a lock. takeMu serializes everything that
	// starts or ends a take, record/stop included, so a take can't start
	// between REC stopping the recorder and its .mid being written.
	// takeSeq numbers takes (under takeMu).
	takeMu  sync.Mutex
	take    atomic.Pointer[lessonTake]
	takeSeq uint64
}

// Start compiles the stylesheet, wires all routes, launches the meter
// broadcast loop, and blocks serving HTTP.
func Start(cfg *config.Config, engine *audio.Engine, st *store.Store) error {
	// Compile the Stylus source once, up front. Failing fast here beats
	// discovering a stylesheet typo on the first browser request.
	css, err := styl.Compile(stylSource, styl.Options{})
	if err != nil {
		return serr.Wrap(err, "msg", "compiling main.styl")
	}

	srv := &Server{
		cfg:    cfg,
		engine: engine,
		store:  st,
		css:    css,
		hub: rweb.NewSSEHub(rweb.SSEHubOptions{
			ChannelSize: 32,
			// Passing an options struct leaves MaxDropped at its zero value,
			// which *disables* eviction (the documented default of 3 only
			// applies without options). A stalled tab would then stay
			// registered forever. 25 consecutive drops ≈ 2 s of meter frames
			// on top of the 32-frame buffer: only a truly stuck client trips it.
			MaxDropped:        25,
			HeartbeatInterval: 15 * time.Second,
		}),
	}

	s := srv.httpServer(rweb.ServerOptions{Address: cfg.HTTPAddr})

	// Before serving: the page renders the metronome from the engine.
	srv.initMetronome()

	go srv.meterLoop()

	// Say who can reach the console (N-039). There's no login, so LAN mode
	// means every machine on the network can drive it. That is worth a
	// warning, since it is either deliberate (a tablet control surface) or a
	// config mistake.
	if bindsLoopbackOnly(cfg.HTTPAddr) {
		logger.Info("Web UI listening (this computer only)", "addr", cfg.HTTPAddr,
			"lan", "start with -addr :8000 to use a tablet or another machine as a control surface")
	} else {
		logger.WarnF("Web UI listening on %s: any machine on the network can control the console (no login). Use -addr 127.0.0.1:8000 to keep it local.", cfg.HTTPAddr)
	}
	return s.Run()
}

// httpServer builds the rweb server: options, middleware and every route.
// Split from Start so a test can serve the real route table and middleware
// on a random port (opts.Address "127.0.0.1:0", opts.ReadyChan) without the
// meter loop or a fixed address. opts carries the address; the body cap is
// set here for every caller.
func (srv *Server) httpServer(opts rweb.ServerOptions) *rweb.Server {
	opts.Verbose = false
	// Every request body here is a small JSON command (a note, a param,
	// a scene name); nothing uploads files. rweb refuses a Content-Length
	// over the cap with 413 before any handler runs and without allocating
	// for it, and cuts a chunked body off at the cap. Its default is 100 MB,
	// which would let any client on the LAN make the audio process buffer
	// that much per request.
	opts.MaxRequestBodySize = maxRequestBody
	s := rweb.NewServer(opts)

	// recoverPanics first so it wraps everything after it, including the
	// origin check and request logging. The loopback Host check (N-039)
	// joins only when the bind address is local-only; see loopbackHostOnly.
	mw := []rweb.Handler{recoverPanics}
	if bindsLoopbackOnly(opts.Address) {
		mw = append(mw, loopbackHostOnly)
	}
	mw = append(mw, sameOriginWrites, rweb.RequestInfo)
	s.Use(mw...)

	// Pages & assets
	s.Get("/", srv.pageHandler)
	s.Get("/styles.css", func(ctx rweb.Context) error { return rweb.CSS(ctx, srv.css) })
	s.Get("/assets/app.js", func(ctx rweb.Context) error { return rweb.JS(ctx, appJS) })
	s.Get("/events", srv.hub.Handler(s))
	// Piano notes and the pedal, one socket per tab (N-001, play.go). A
	// GET handshake, so it passes the middleware above like any route.
	s.WebSocketWithOptions("/ws/play", playSocketOptions, srv.playSocket)

	// Control API
	api := s.Group("/api")
	api.Get("/state", srv.stateHandler)
	api.Get("/modules", srv.modulesHandler)
	api.Get("/scenes", srv.scenesListHandler)
	api.Get("/lessons", srv.lessonsHandler)
	api.Get("/tour", srv.tourHandler)
	api.Get("/tutorial/progress", srv.tutorialProgressHandler)
	api.Post("/tutorial/pass", srv.tutorialPassHandler)
	api.Post("/tutorial/take/start", srv.takeStartHandler)
	api.Post("/tutorial/take/stop", srv.takeStopHandler)
	api.Get("/soundfonts", srv.soundfontsHandler)
	api.Get("/midifiles", srv.midiFilesHandler)
	api.Get("/wavfiles", srv.wavFilesHandler)
	api.Post("/channel/:id/param", srv.channelParamHandler)
	api.Post("/channel/:id/source", srv.channelSourceHandler)
	api.Post("/channel/:id/source-param", srv.sourceParamHandler)
	api.Post("/channel/:id/note", srv.noteHandler)
	api.Post("/channel/:id/pedal", srv.pedalHandler)
	api.Post("/channel/:id/midi", srv.midiControlHandler)
	api.Post("/channel/:id/group", srv.channelGroupHandler)
	api.Post("/channel/:id/module/add", srv.moduleAddHandler)
	api.Post("/channel/:id/module/remove", srv.moduleRemoveHandler)
	api.Post("/channel/:id/module/param", srv.moduleParamHandler)
	api.Post("/group/:id/param", srv.groupParamHandler)
	api.Post("/master/param", srv.masterParamHandler)
	api.Post("/scene/save", srv.sceneSaveHandler)
	api.Post("/scene/recall", srv.sceneRecallHandler)
	api.Post("/scene/delete", srv.sceneDeleteHandler)
	api.Post("/record/start", srv.recordStartHandler)
	api.Post("/record/stop", srv.recordStopHandler)
	api.Post("/click", srv.clickHandler)
	api.Post("/metronome", srv.metronomeHandler)
	api.Post("/setting", srv.settingHandler)
	return s
}

// metroInfo lets every tab flash the CLICK key in step with the engine's
// beats (N-021). A frame every 80 ms is too coarse to flash on arrival, so
// the frame says when the next beat is due and the tab schedules the flash
// itself; each frame re-aims that timer.
//
// The record and tutorial count-ins, and the Listen demo, use the same
// frames to land on the running metronome's beats (N-057, N-059): `beat`
// is the 0-based index of the next click (a downbeat when beat % per == 0),
// and from its time they project the beats after it, re-anchoring on every
// frame so a tempo change or re-phase moves them too (N-060). The
// projection needs the beat length. BPM is the engine's tempo, already
// clamped, rather than the tab's BPM input, which can hold a half-typed
// value ("1" on the way to "110") the engine never received.
type metroInfo struct {
	Beat uint64  `json:"beat"` // beats sounded this run; 0 = not started yet
	Pos  int     `json:"pos"`  // bar position of the next beat; 0 = accent
	Per  int     `json:"per"`  // beats per bar
	Next float64 `json:"next"` // ms until the next beat; -1 = unknown
	BPM  float64 `json:"bpm"`  // the engine's tempo; one beat = 60000/BPM ms
}

// meterLoop broadcasts console levels ~12.5 times per second — fast enough
// for lively meters, slow enough to be negligible load. Reading the packed
// meter atomics is wait-free, so this loop never disturbs the audio thread.
func (srv *Server) meterLoop() {
	type sideLevels struct {
		PL float32 `json:"pl"`
		RL float32 `json:"rl"`
		PR float32 `json:"pr"`
		RR float32 `json:"rr"`
	}
	// midiInfo rides the meter broadcast so every open tab sees transport
	// state/position without polling — the meter cadence (~12.5 Hz) is already
	// exactly right for a position readout.
	type midiInfo struct {
		State string  `json:"state"`
		Pos   float64 `json:"pos"`
		Len   float64 `json:"len"`
	}
	// levels builds one meter entry with every value forced finite.
	// encoding/json refuses NaN/±Inf, and one bad float fails the whole
	// frame, freezing meters, record clock and MIDI readouts in every tab.
	// The strips contain their own faults, so this should never trigger; it
	// keeps the UI stream alive even if something upstream slips through.
	levels := func(pl, rl, pr, rr float32) sideLevels {
		fin := func(v float32) float32 {
			if v-v != 0 {
				return 0
			}
			return v
		}
		return sideLevels{fin(pl), fin(rl), fin(pr), fin(rr)}
	}

	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()

	con := srv.engine.Console
	// lastFaults/faultsRising implement edge-triggered fault logging: a
	// plugin that emits NaN every block would otherwise log 12 lines a
	// second. One line when a strip starts faulting; it re-arms after a
	// quiet tick.
	lastFaults := make([]uint64, len(con.Channels))
	faultsRising := make([]bool, len(con.Channels))

	for range tick.C {
		anyFaults := false
		for i, ch := range con.Channels {
			f := ch.Faults()
			rising := f > lastFaults[i]
			if rising && !faultsRising[i] {
				logger.LogErr(serr.New("channel produced non-finite audio or a module panicked; strip silenced and reset",
					"channel", strconv.Itoa(ch.ID), "faultBlocks", strconv.FormatUint(f, 10)))
			}
			faultsRising[i] = rising
			lastFaults[i] = f
			anyFaults = anyFaults || f > 0
		}

		// No tab is listening: skip building and encoding a frame nobody
		// will read. (The fault check above still runs, so logs stay live.)
		if srv.hub.ClientCount() == 0 {
			continue
		}

		payload := struct {
			Ch         []sideLevels `json:"ch"`
			Grp        []sideLevels `json:"grp"`
			Master     sideLevels   `json:"master"`
			Midi       []*midiInfo  `json:"midi,omitempty"`
			Recording  bool         `json:"recording"`
			RecSeconds float64      `json:"recSeconds"`
			// RecDropped counts blocks the take lost because the disk fell
			// behind; RecError is set once a write has failed and nothing
			// more is reaching the file. Both omitted while healthy.
			RecDropped uint64 `json:"recDropped,omitempty"`
			RecError   string `json:"recError,omitempty"`
			// Faults is per-channel (aligned with Ch): blocks silenced by
			// the strip's non-finite guard or a panicking insert. Omitted
			// entirely while every strip is clean, like Midi.
			Faults       []uint64 `json:"faults,omitempty"`
			MasterFaults uint64   `json:"masterFaults,omitempty"`
			// Gen is the count of control changes pushed so far (push.go);
			// a tab compares it with the last "ctl"/"stale" gen it saw.
			Gen uint64 `json:"gen"`
			// Clip counts (N-029): blocks each meter saw at full scale,
			// cumulative, aligned with Ch/Grp. A tab latches a meter's
			// clip LED when its count grows. Omitted until anything clips.
			Clips       []uint64 `json:"clips,omitempty"`
			GrpClips    []uint64 `json:"grpClips,omitempty"`
			MasterClips uint64   `json:"masterClips,omitempty"`
			// Metro is present only while the metronome runs.
			Metro *metroInfo `json:"metro,omitempty"`
		}{}

		if anyFaults {
			payload.Faults = append([]uint64(nil), lastFaults...)
		}
		payload.MasterFaults = con.Master.Faults()

		anyMidi := false
		for _, ch := range con.Channels {
			payload.Ch = append(payload.Ch, levels(ch.Meter.Levels()))

			// Positionally aligned with Ch; nil for channels without a player,
			// so the JSON stays tiny when the feature is idle.
			var mi *midiInfo
			if mp, isMidi := ch.Source().(*source.MidiPlayer); isMidi {
				mi = &midiInfo{State: mp.PlayState(), Pos: mp.PosSeconds(), Len: mp.LengthSeconds()}
				anyMidi = true
			}
			payload.Midi = append(payload.Midi, mi)
		}
		if !anyMidi {
			payload.Midi = nil
		}
		for _, g := range con.Groups {
			payload.Grp = append(payload.Grp, levels(g.Meter.Levels()))
		}
		payload.Master = levels(con.Master.Meter.Levels())
		payload.Clips = clipCounts(len(con.Channels), func(i int) uint64 { return con.Channels[i].Meter.Clips() })
		payload.GrpClips = clipCounts(len(con.Groups), func(i int) uint64 { return con.Groups[i].Meter.Clips() })
		payload.MasterClips = con.Master.Meter.Clips()

		if rec := srv.engine.Recorder(); rec != nil {
			payload.Recording = true
			payload.RecSeconds = rec.Seconds()
			payload.RecDropped = rec.Dropped()
			if err := rec.Err(); err != nil {
				payload.RecError = err.Error()
			}
		}

		// Read gen and broadcast under pushMu, so no ctl event with a lower
		// gen can land in a client's queue after this frame. The metronome
		// is read under it too: a tab sets its CLICK key from both the
		// frame and the "on" push, and a frame read before a toggle but
		// queued after its push would flick the key back for a frame.
		srv.pushMu.Lock()
		payload.Gen = srv.gen
		payload.Metro = srv.metroFrame()
		srv.hub.BroadcastAny("meters", payload)
		srv.pushMu.Unlock()
	}
}

// metroFrame is the metronome's part of a meter frame: nil while it is off,
// otherwise where the engine's beat clock stands, for the tabs' beat flash.
func (srv *Server) metroFrame() *metroInfo {
	st := srv.engine.Metronome()
	if !st.On {
		return nil
	}
	pos := srv.engine.MetronomePos()
	mi := &metroInfo{Beat: pos.Beat, Pos: pos.BarPos, Per: st.Beats, Next: -1, BPM: st.BPM}
	// Beat 0: the callback hasn't run a block of this run yet (just
	// started, or no audio device, as in the UI harness), so the countdown
	// is stale. "Unknown" keeps tabs from flashing on it.
	if pos.Beat > 0 {
		mi.Next = float64(pos.ToNext) * 1000 / float64(srv.engine.SampleRate())
	}
	return mi
}

// clipCounts collects n meters' clip counts, or nil when none has clipped,
// so a clean console's frames don't carry a row of zeros.
func clipCounts(n int, clips func(i int) uint64) []uint64 {
	out := make([]uint64, n)
	anyClip := false
	for i := range out {
		out[i] = clips(i)
		anyClip = anyClip || out[i] > 0
	}
	if !anyClip {
		return nil
	}
	return out
}
