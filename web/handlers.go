package web

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rohanthewiz/go-daw/audio"
	"github.com/rohanthewiz/go-daw/audio/source"
	"github.com/rohanthewiz/go-daw/mixer"
	"github.com/rohanthewiz/go-daw/module"
	"github.com/rohanthewiz/go-daw/tour"
	"github.com/rohanthewiz/go-daw/tutorial"
	"github.com/rohanthewiz/go-daw/web/ui"
	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/rweb"
	"github.com/rohanthewiz/serr"
)

// fail logs once at the handler boundary and returns the HTTP error.
// Centralizing this keeps the "log once, at the edge" rule from the serr
// philosophy intact — inner layers only wrap and bubble.
func fail(ctx rweb.Context, err error, status int) error {
	logger.LogErr(err)
	return ctx.WriteError(err, status)
}

func ok(ctx rweb.Context) error {
	return ctx.WriteJSON(map[string]bool{"ok": true})
}

// channel resolves the :id path param to a mixer channel.
func (srv *Server) channel(ctx rweb.Context) (*mixer.Channel, error) {
	idStr := ctx.Request().Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return nil, serr.New("invalid channel id", "id", idStr)
	}
	return srv.channelByID(id)
}

// channelByID resolves a 1-based channel number, as the play socket carries
// it in each message rather than in a path (play.go).
func (srv *Server) channelByID(id int) (*mixer.Channel, error) {
	if id < 1 || id > len(srv.engine.Console.Channels) {
		return nil, serr.New("invalid channel id", "id", strconv.Itoa(id))
	}
	return srv.engine.Console.Channels[id-1], nil
}

// decodeBody reads the JSON request body into a T.
//
// rweb (≥ v0.5) reads bodies lazily: Body() returns nil when the read fails
// (over maxRequestBody, a client that stalls or leaves) and reports why only
// through BodyErr. Checking it first turns that case into its real cause
// instead of a misleading "unexpected end of JSON input"; rweb answers it
// with the matching status (413, 408, 400) whatever the handler writes.
func decodeBody[T any](ctx rweb.Context) (T, error) {
	var v T
	body := ctx.Request().Body()
	if err := ctx.Request().BodyErr(); err != nil {
		return v, serr.Wrap(err, "msg", "reading request body")
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return v, serr.Wrap(err, "msg", "invalid JSON body")
	}
	return v, nil
}

// ---- pages & info ----

func (srv *Server) pageHandler(ctx rweb.Context) error {
	scenes, err := srv.store.List()
	if err != nil {
		logger.LogErr(err, "msg", "listing scenes for page; continuing with none")
	}
	metro := srv.engine.Metronome()
	html := ui.MixerPage(ui.PageData{
		Console:    srv.engine.Console,
		Scenes:     scenes,
		Recording:  srv.engine.Recorder() != nil,
		Duplex:     srv.engine.Duplex,
		Soundbanks: srv.listSoundbanks(),
		MidiFiles:  srv.listMidiFiles(),
		WavFiles:   srv.listWavFiles(),
		// The metronome renders from the engine, which holds the live
		// state: it was loaded from the saved settings at startup and every
		// tab's changes since went through it (N-021). The settings may lag
		// it by the client's save debounce; the engine never does.
		MetroOn:    metro.On,
		MetroBPM:   fmtBPM(metro.BPM),
		MetroBeats: strconv.Itoa(metro.Beats),
		// Default on: the count-in is the pedagogically safer choice, so a
		// fresh profile gets it and only an explicit uncheck persists "0".
		TutCountIn: srv.setting("tut.countin", "1") != "0",
		// Default off: recording every pass writes two files per lesson
		// run, which a player should opt into (N-013).
		TutRec: srv.setting("tut.rec", "0") == "1",
		// Default 0, so a fresh profile is a first visit and the tour opens
		// itself; finishing or dismissing it persists the catalog version,
		// and it auto-opens again only on steps a later version adds (N-027).
		TourSeen:    tourSeen(srv.setting("tour.seen", "0")),
		TourVersion: tour.Version(),
	})
	return ctx.WriteHTML(html)
}

// listSoundbanks scans the configured directory for .sf2 files. Scanned per
// page render (not cached) so dropping a new bank into the folder shows up on
// the next reload without a restart; the directory holds a handful of files,
// so the ReadDir cost is noise.
func (srv *Server) listSoundbanks() (banks []string) {
	entries, err := os.ReadDir(srv.cfg.SoundbanksDir)
	if err != nil {
		logger.LogErr(serr.Wrap(err, "dir", srv.cfg.SoundbanksDir), "msg", "scanning soundbanks; offering none")
		return nil
	}
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".sf2") {
			continue
		}
		banks = append(banks, filepath.Join(srv.cfg.SoundbanksDir, e.Name()))
	}
	return banks
}

// soundfontsHandler exposes the bank list to the client (used after structural
// changes without a full page reload).
func (srv *Server) soundfontsHandler(ctx rweb.Context) error {
	return ctx.WriteJSON(srv.listSoundbanks())
}

// listMidiFiles scans the configured directory for .mid/.midi songs — the
// exact drop-a-file-and-reload discipline listSoundbanks establishes, and for
// the same reason: the folder is tiny, so a per-render ReadDir is noise.
//
// The recordings folder follows, for lesson takes' .mid files (N-013): the
// same two roots mixer.SourceDirs allows for MIDI, as listWavFiles does for
// WAVs. A missing songs folder is still logged (it ships with demo.mid, so
// its absence is a config mistake); a missing recordings folder is the
// normal state until the first take, so it is not.
func (srv *Server) listMidiFiles() (files []string) {
	for _, dir := range []string{srv.cfg.MidiDir, srv.cfg.RecordingsDir} {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if dir == srv.cfg.MidiDir || !os.IsNotExist(err) {
				logger.LogErr(serr.Wrap(err, "dir", dir), "msg", "scanning midi files; skipping folder")
			}
			continue
		}
		for _, e := range entries {
			ext := filepath.Ext(e.Name())
			if e.IsDir() || (!strings.EqualFold(ext, ".mid") && !strings.EqualFold(ext, ".midi")) {
				continue
			}
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	return files
}

// midiFilesHandler exposes the song list to the client.
func (srv *Server) midiFilesHandler(ctx rweb.Context) error {
	return ctx.WriteJSON(srv.listMidiFiles())
}

// listWavFiles scans the samples folder, then the recordings folder, for
// .wav files: the same two roots mixer.SourceDirs allows (N-039), so every
// file offered can be loaded and nothing else can. Samples come first
// because they are what a user deliberately put there; bounces follow in
// name (= timestamp) order. Same per-render scan as the other lists.
//
// A missing folder is the normal state (samples/ until the user adds one,
// recordings/ until the first take), so unlike the bank scan it is not
// logged: that would be an error line on every page load.
func (srv *Server) listWavFiles() (files []string) {
	for _, dir := range []string{srv.cfg.SamplesDir, srv.cfg.RecordingsDir} {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !os.IsNotExist(err) {
				logger.LogErr(serr.Wrap(err, "dir", dir), "msg", "scanning wav files; skipping folder")
			}
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".wav") {
				continue
			}
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	return files
}

// wavFilesHandler exposes the WAV list to the client, like the bank and song
// lists.
func (srv *Server) wavFilesHandler(ctx rweb.Context) error {
	return ctx.WriteJSON(srv.listWavFiles())
}

func (srv *Server) stateHandler(ctx rweb.Context) error {
	return ctx.WriteJSON(map[string]any{
		"scene":     srv.engine.Console.Snapshot(),
		"recording": srv.engine.Recorder() != nil,
		"duplex":    srv.engine.Duplex,
		"modules":   module.Available(),
	})
}

func (srv *Server) modulesHandler(ctx rweb.Context) error {
	return ctx.WriteJSON(module.Available())
}

// lessonsHandler serves the built-in tutorial catalog. Lessons are static
// compiled-in data, so the client fetches once at page load and drives the
// whole tutorial from that snapshot.
func (srv *Server) lessonsHandler(ctx rweb.Context) error {
	return ctx.WriteJSON(tutorial.Lessons())
}

// tourHandler serves the getting-started tour, filtered to what this instance
// can actually demonstrate. Filtering here rather than in the client keeps the
// capability checks next to the state that answers them (engine duplex flag,
// console geometry, the same directory scans the source selectors use) and
// means the client never has to reason about why a step should be hidden.
//
// A filter error means a step names a capability that does not exist — an
// authoring bug the test suite catches, but if one ever shipped, an unfiltered
// tour that shows one step too many beats no tour at all.
func (srv *Server) tourHandler(ctx rweb.Context) error {
	steps, err := tour.Filter(tour.Available{
		Duplex:    srv.engine.Duplex,
		Soundbank: len(srv.listSoundbanks()) > 0,
		Midi:      len(srv.listSoundbanks()) > 0 && len(srv.listMidiFiles()) > 0,
		Groups:    len(srv.engine.Console.Groups) > 0,
	})
	if err != nil {
		logger.LogErr(err, "msg", "filtering tour steps; serving the full catalog")
		return ctx.WriteJSON(tour.Steps())
	}
	return ctx.WriteJSON(steps)
}

// ---- channel parameters ----

type paramReq struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

func (srv *Server) channelParamHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	req, err := decodeBody[paramReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	if err := ch.ApplyParam(req.Name, req.Value); err != nil {
		return fail(ctx, err, 400)
	}
	srv.pushCtl(ctx, ctlChange{T: "ch", ID: ch.ID, Param: req.Name, V: req.Value})
	return ok(ctx)
}

// sourceParamHandler adjusts live parameters of the current source (today:
// the oscillator's freq/level) without rebuilding it. Levels and frequency
// are clamped (mixer.ClampSourceLevel/ClampOscFreq): a level of +1000 dB
// is 1e50 linear, which overflows float32 to Inf on the first sample.
func (srv *Server) sourceParamHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	req, err := decodeBody[paramReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	// v is the value as applied (clamped, rounded to an index, or 0/1),
	// which is what other tabs are told; see pushCtl.
	v := req.Value
	switch src := ch.Source().(type) {
	case *source.Oscillator:
		switch req.Name {
		case "osc.freq":
			v = mixer.ClampOscFreq(req.Value)
			src.FreqHz.Set(v)
		case "osc.level":
			v = mixer.ClampSourceLevel(req.Value)
			src.LevelDB.Set(v)
		default:
			return fail(ctx, serr.New("unknown source parameter", "param", req.Name), 400)
		}
	case *source.PolySynth:
		switch req.Name {
		case "synth.level":
			v = mixer.ClampSourceLevel(req.Value)
			src.LevelDB.Set(v)
		case "synth.preset":
			// Live like sfont.program: queued through the synth's event ring
			// and latched per note-on, so sounding notes keep their timbre.
			// Range-checked here (SetPreset silently ignores bad indices,
			// which suits scene recall but would hide a client bug).
			i := int(req.Value)
			if i < 0 || i >= len(source.SynthPresetNames()) {
				return fail(ctx, serr.New("synth preset out of range", "preset", strconv.Itoa(i)), 400)
			}
			src.SetPreset(i)
			v = float64(i)
		default:
			return fail(ctx, serr.New("unknown source parameter", "param", req.Name), 400)
		}
	case *source.SFSynth:
		switch req.Name {
		case "sfont.level":
			v = mixer.ClampSourceLevel(req.Value)
			src.LevelDB.Set(v)
		case "sfont.program":
			// Program changes are live (queued through the synth's event ring),
			// so switching instruments never rebuilds the source or drops notes.
			src.SetProgram(int(req.Value))
			v = float64(src.Program())
		case "sfont.drums":
			// Live too: the toggle rides the ring, releasing sounding notes
			// before rerouting to the GM percussion channel.
			src.SetDrums(req.Value >= 0.5)
			v = boolV(req.Value >= 0.5)
		case "sfont.fx":
			// The bank's own reverb/chorus, live through the ring (N-015).
			src.SetFX(req.Value >= 0.5)
			v = boolV(req.Value >= 0.5)
		case "sfont.kit":
			// Kit select is a program change on the percussion channel — live
			// through the ring like program, so switching kits never rebuilds.
			src.SetDrumKit(int(req.Value))
			v = float64(int(req.Value))
		default:
			return fail(ctx, serr.New("unknown source parameter", "param", req.Name), 400)
		}
	case *source.MidiPlayer:
		switch req.Name {
		case "midi.level":
			v = mixer.ClampSourceLevel(req.Value)
			src.LevelDB.Set(v)
		case "midi.fx":
			src.SetFX(req.Value >= 0.5) // as sfont.fx
			v = boolV(req.Value >= 0.5)
		case "midi.loop":
			// Control-plane atomic the player reads at the song's end, so a
			// toggle applies to the running song (N-017; it used to wait
			// for the next play, a limit of meltysynth's sequencer).
			src.SetLoop(req.Value >= 0.5)
			v = boolV(req.Value >= 0.5)
		default:
			return fail(ctx, serr.New("unknown source parameter", "param", req.Name), 400)
		}
	default:
		return fail(ctx, serr.New("channel source has no adjustable parameters"), 400)
	}
	srv.pushCtl(ctx, ctlChange{T: "src", ID: ch.ID, Param: req.Name, V: v})
	return ok(ctx)
}

// ---- MIDI file transport ----

type midiCtlReq struct {
	Action string  `json:"action"` // "play" | "pause" | "stop" | "seek"
	Pos    float64 `json:"pos"`    // seek target in seconds (N-017)
}

// midiControlHandler drives the MidiPlayer transport. A dedicated endpoint
// (rather than riding source-param) because transport commands are discrete
// events with ordering semantics, not continuous values to debounce — the
// same reasoning that keeps note and pedal events on their own routes.
func (srv *Server) midiControlHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	req, err := decodeBody[midiCtlReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	mp, isMidi := ch.Source().(*source.MidiPlayer)
	if !isMidi {
		// 409 mirrors note/pedal: wrong source type is a state conflict.
		return fail(ctx, serr.New("channel source is not a midi player", "channel", strconv.Itoa(ch.ID)), 409)
	}
	switch req.Action {
	case "play":
		mp.Play()
	case "pause":
		mp.Pause()
	case "stop":
		mp.Stop()
	case "seek":
		// Live through the player's ring like the other commands; it
		// clamps to the song, and the position comes back on the meter
		// stream like any other movement of the playhead.
		mp.Seek(req.Pos)
	default:
		return fail(ctx, serr.New("unknown transport action", "action", req.Action), 400)
	}
	return ok(ctx)
}

// ---- virtual piano ----

type noteReq struct {
	Note     int     `json:"note"`     // MIDI note number 0..127
	On       bool    `json:"on"`       // true = key down, false = key up
	Velocity float64 `json:"velocity"` // 0..1; ignored for note-off
}

// noteHandler feeds virtual-piano key events into the channel's PolySynth.
// Deliberately bypasses the debounced param path: every keypress matters, and
// PolySynth's internal lock-free ring makes each call wait-free with respect
// to the audio thread, so there is nothing to coalesce.
//
// Tabs send notes over the play socket when it is open (play.go); this POST
// is their fallback while it (re)connects, and the route scripts use.
func (srv *Server) noteHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	req, err := decodeBody[noteReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	if status, err := srv.applyNote(tabID(ctx), ch.ID, req); err != nil {
		return fail(ctx, err, status)
	}
	return ok(ctx)
}

// applyNote is a note event from either path, the POST above or the play
// socket: validate, play it, and push it to the other tabs. src is the
// sending tab's ID for the push ("" when unknown). A refusal comes back with
// the HTTP status the POST answers it with; the socket sends its message.
func (srv *Server) applyNote(src string, chID int, req noteReq) (int, error) {
	ch, err := srv.channelByID(chID)
	if err != nil {
		return 400, err
	}
	if req.Note < 0 || req.Note > 127 {
		return 400, serr.New("note out of range", "note", strconv.Itoa(req.Note))
	}
	// Any NotePlayer will do — PolySynth and SFSynth share the interface, so
	// the piano/tutorial work identically over either instrument.
	syn, isSynth := ch.Source().(source.NotePlayer)
	if !isSynth {
		// 409 (not 400) so the client can distinguish "wrong source type" —
		// e.g. someone swapped the source mid-performance — from a bad request.
		return 409, serr.New("channel source is not a synth", "channel", strconv.Itoa(ch.ID))
	}
	if req.On {
		syn.NoteOn(req.Note, req.Velocity)
	} else {
		syn.NoteOff(req.Note)
	}
	srv.captureNote(ch.ID, req) // into a lesson take, if one records this channel (N-013)
	srv.pushNote(src, ch.ID, req.Note, req.On)
	return 0, nil
}

type pedalReq struct {
	Down bool `json:"down"` // true = pedal pressed
}

// pedalHandler feeds sustain-pedal (CC64) events to the channel's instrument.
// Separate from noteHandler because a pedal event has no note number and a
// different capability check: sources opt in via Sustainer, not NotePlayer.
// Like notes, it is the play socket's fallback (play.go).
func (srv *Server) pedalHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	req, err := decodeBody[pedalReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	if status, err := srv.applyPedal(ch.ID, req.Down); err != nil {
		return fail(ctx, err, status)
	}
	return ok(ctx)
}

// applyPedal is a pedal event from either path; see applyNote.
func (srv *Server) applyPedal(chID int, down bool) (int, error) {
	ch, err := srv.channelByID(chID)
	if err != nil {
		return 400, err
	}
	sus, canSustain := ch.Source().(source.Sustainer)
	if !canSustain {
		// 409 mirrors applyNote: "this source can't do that" is a state
		// conflict, not a malformed request.
		return 409, serr.New("channel source has no sustain pedal", "channel", strconv.Itoa(ch.ID))
	}
	sus.Sustain(down)
	srv.capturePedal(ch.ID, down)
	return 0, nil
}

func (srv *Server) channelSourceHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	req, err := decodeBody[mixer.SourceState](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	if req.Type == "live" && !srv.engine.Duplex {
		return fail(ctx, serr.New("live input unavailable (engine is playback-only)"), 400)
	}
	if err := srv.engine.Console.SetChannelSource(ch, req); err != nil {
		return fail(ctx, err, 400)
	}
	srv.pushStale(ctx, staleLayout)
	return ok(ctx)
}

func (srv *Server) channelGroupHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	req, err := decodeBody[struct {
		Group int `json:"group"`
	}](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	if req.Group < 0 || req.Group > len(srv.engine.Console.Groups) {
		return fail(ctx, serr.New("group out of range"), 400)
	}
	ch.GroupIdx.Store(int32(req.Group))
	srv.pushCtl(ctx, ctlChange{T: "ch", ID: ch.ID, Param: "group", V: float64(req.Group)})
	return ok(ctx)
}

// ---- modules ----

func (srv *Server) moduleAddHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	req, err := decodeBody[struct {
		Name string `json:"name"`
	}](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}

	m, err := module.Create(req.Name)
	if err != nil {
		return fail(ctx, err, 404)
	}
	con := srv.engine.Console
	if err := m.Init(con.SampleRate, con.MaxBlock); err != nil {
		return fail(ctx, serr.Wrap(err, "module", req.Name), 500)
	}
	// Defaults for everything the new instance doesn't share with one
	// already in the console (cross_fader's linked position), so adding a
	// second cross_fader doesn't move the crossfade under the others.
	con.SetModuleDefaults(m)
	ch.AddModule(m)
	srv.pushStale(ctx, staleLayout)
	return ok(ctx)
}

func (srv *Server) moduleRemoveHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	// mid (the insert's stable instance ID) is what the page sends; index
	// stays for scripts and smoke tests. A mid that no longer names an
	// insert is a 409: the request is fine, the chain moved under it.
	req, err := decodeBody[struct {
		Index int    `json:"index"`
		Mid   uint64 `json:"mid"`
	}](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	if req.Mid != 0 {
		if err := ch.RemoveModuleID(req.Mid); err != nil {
			return fail(ctx, err, 409)
		}
	} else if err := ch.RemoveModule(req.Index); err != nil {
		return fail(ctx, err, 400)
	}
	srv.pushStale(ctx, staleLayout)
	return ok(ctx)
}

func (srv *Server) moduleParamHandler(ctx rweb.Context) error {
	ch, err := srv.channel(ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	req, err := decodeBody[struct {
		Index int     `json:"index"`
		Mid   uint64  `json:"mid"` // stable instance ID; preferred over index (see moduleRemoveHandler)
		ID    string  `json:"id"`
		Value float64 `json:"value"`
	}](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	var m module.AudioModule
	if req.Mid != 0 {
		if m, _, err = ch.ModuleByID(req.Mid); err != nil {
			return fail(ctx, err, 409)
		}
	} else {
		mods := ch.Modules()
		if req.Index < 0 || req.Index >= len(mods) {
			return fail(ctx, serr.New("module index out of range"), 400)
		}
		m = mods[req.Index]
	}
	// Every instance of this module type is read before and after the set,
	// so a param the type shares between instances (cross_fader's linked
	// position) moves the matching slider on every channel, in every tab.
	readings := sameTypeParams(srv.engine.Console, m.Name(), req.ID)
	// Clamped to the module's declared range (and unknown IDs rejected):
	// see mixer.SetModuleParam for the values that otherwise hang or
	// poison the audio thread.
	if err := mixer.SetModuleParam(m, req.ID, req.Value); err != nil {
		return fail(ctx, err, 400)
	}
	srv.pushCtl(ctx, moduleParamChanges(readings, req.ID)...)
	return ok(ctx)
}

// ---- group & master ----

func (srv *Server) groupParamHandler(ctx rweb.Context) error {
	idStr := ctx.Request().Param("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id < 1 || id > len(srv.engine.Console.Groups) {
		return fail(ctx, serr.New("invalid group id", "id", idStr), 400)
	}
	g := srv.engine.Console.Groups[id-1]

	req, err := decodeBody[paramReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	v := req.Value
	switch req.Name {
	case "gain":
		v = clamp(req.Value, -60, 12)
		g.GainDB.Set(v)
	case "mute":
		v = boolV(req.Value >= 0.5)
		g.Mute.Store(v == 1)
	default:
		return fail(ctx, serr.New("unknown group parameter", "param", req.Name), 400)
	}
	srv.pushCtl(ctx, ctlChange{T: "grp", ID: id, Param: req.Name, V: v})
	return ok(ctx)
}

func (srv *Server) masterParamHandler(ctx rweb.Context) error {
	req, err := decodeBody[paramReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	switch req.Name {
	case "gain":
		v := clamp(req.Value, -60, 12)
		srv.engine.Console.Master.GainDB.Set(v)
		srv.pushCtl(ctx, ctlChange{T: "master", Param: req.Name, V: v})
	default:
		return fail(ctx, serr.New("unknown master parameter", "param", req.Name), 400)
	}
	return ok(ctx)
}

// ---- scenes (digital memory) ----

type sceneReq struct {
	Name string `json:"name"`
}

// maxSceneNameRunes bounds scene names: they are shown in a dropdown and
// stored as a primary key, and nothing about a mix needs a paragraph.
const maxSceneNameRunes = 64

// cleanSceneName trims a scene name and rejects ones that are empty, too
// long, or contain control characters (which render invisibly in the
// picker and make two scenes look identical). Only applied on save, so
// scenes saved before this check can still be recalled and deleted.
func cleanSceneName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", serr.New("scene name required")
	}
	if utf8.RuneCountInString(name) > maxSceneNameRunes {
		return "", serr.New("scene name too long", "max", strconv.Itoa(maxSceneNameRunes))
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", serr.New("scene name contains control characters")
		}
	}
	return name, nil
}

func (srv *Server) sceneSaveHandler(ctx rweb.Context) error {
	req, err := decodeBody[sceneReq](ctx)
	if err != nil {
		return fail(ctx, serr.New("scene name required"), 400)
	}
	if req.Name, err = cleanSceneName(req.Name); err != nil {
		return fail(ctx, err, 400)
	}
	blob, err := json.Marshal(srv.engine.Console.Snapshot())
	if err != nil {
		return fail(ctx, serr.Wrap(err), 500)
	}
	if err := srv.store.Save(req.Name, blob); err != nil {
		return fail(ctx, err, 500)
	}
	logger.Info("Scene saved", "name", req.Name)
	srv.pushStale(ctx, staleScenes)
	return ok(ctx)
}

func (srv *Server) sceneRecallHandler(ctx rweb.Context) error {
	req, err := decodeBody[sceneReq](ctx)
	if err != nil || req.Name == "" {
		return fail(ctx, serr.New("scene name required"), 400)
	}
	blob, err := srv.store.Load(req.Name)
	if err != nil {
		return fail(ctx, err, 404)
	}
	var scene mixer.SceneState
	if err := json.Unmarshal(blob, &scene); err != nil {
		return fail(ctx, serr.Wrap(err, "scene", req.Name), 500)
	}
	warnings, err := srv.engine.Console.ApplySceneReport(scene)
	if err != nil {
		return fail(ctx, err, 500)
	}
	logger.Info("Scene recalled", "name", req.Name)
	srv.pushStale(ctx, staleLayout)
	// warnings lists what could not be restored (missing files, unloaded
	// plugins); the client shows them after the reload rather than leaving
	// a silent channel unexplained.
	return ctx.WriteJSON(map[string]any{"ok": true, "warnings": warnings})
}

func (srv *Server) sceneDeleteHandler(ctx rweb.Context) error {
	req, err := decodeBody[sceneReq](ctx)
	if err != nil || req.Name == "" {
		return fail(ctx, serr.New("scene name required"), 400)
	}
	if err := srv.store.Delete(req.Name); err != nil {
		return fail(ctx, err, 500)
	}
	srv.pushStale(ctx, staleScenes)
	return ok(ctx)
}

func (srv *Server) scenesListHandler(ctx rweb.Context) error {
	scenes, err := srv.store.List()
	if err != nil {
		return fail(ctx, err, 500)
	}
	return ctx.WriteJSON(scenes)
}

// ---- recording ----

func (srv *Server) recordStartHandler(ctx rweb.Context) error {
	if _, err := srv.engine.StartRecording(); err != nil {
		return fail(ctx, err, 409)
	}
	return ok(ctx)
}

// recordStopHandler finalizes the take and reports what was actually
// captured: the path (so the UI can say where it went), the duration in the
// file, and — when non-zero/nil — dropped blocks and the write error that
// cut the take short, so a damaged take is announced, not discovered later.
//
// REC can end a lesson take too (N-013): the take is the engine's one
// recorder, lit in every tab. Then the take's .mid is written here and
// named in the answer ("midi"), so the pass is kept whole whichever key
// ended it. takeMu covers the stop and the finish, so a lesson take can't
// start in between and be mistaken for the one that just stopped. The
// match is on the path, which is unique per take (O_EXCL names).
func (srv *Server) recordStopHandler(ctx rweb.Context) error {
	srv.takeMu.Lock()
	defer srv.takeMu.Unlock()
	rec := srv.engine.Recorder()
	path, seconds, err := srv.engine.StopRecording()
	if err != nil {
		return fail(ctx, err, 409)
	}
	resp := map[string]any{"path": path, "seconds": seconds}
	if rec != nil {
		if d := rec.Dropped(); d > 0 {
			resp["dropped"] = d
		}
		if werr := rec.Err(); werr != nil {
			resp["error"] = werr.Error()
		}
	}
	if t := srv.take.Load(); t != nil && t.rec.Path() == path {
		srv.finishTake(t, resp)
	}
	return ctx.WriteJSON(resp)
}

// ---- tutorial progress ----

type lessonPassReq struct {
	Lesson string `json:"lesson"` // lesson name (the stable identity, not catalog index)
	Misses int    `json:"misses"` // wrong-note count for this completed run
}

// tutorialPassHandler records one completed lesson run. Posted by the client
// only at the moment a lesson finishes, so unlike faders there is nothing to
// debounce — each post is a discrete achievement.
func (srv *Server) tutorialPassHandler(ctx rweb.Context) error {
	req, err := decodeBody[lessonPassReq](ctx)
	if err != nil || req.Lesson == "" {
		return fail(ctx, serr.New("lesson name required"), 400)
	}
	if req.Misses < 0 {
		return fail(ctx, serr.New("misses cannot be negative"), 400)
	}
	if err := srv.store.RecordLessonPass(req.Lesson, req.Misses); err != nil {
		return fail(ctx, err, 500)
	}
	logger.Info("Lesson completed", "lesson", req.Lesson, "misses", strconv.Itoa(req.Misses))
	return ok(ctx)
}

func (srv *Server) tutorialProgressHandler(ctx rweb.Context) error {
	list, err := srv.store.ListProgress()
	if err != nil {
		return fail(ctx, err, 500)
	}
	return ctx.WriteJSON(list)
}

// ---- metronome ----

type clickReq struct {
	Accent bool `json:"accent"` // true = bar-start click (higher, louder)
}

// clickHandler fires one click. The record and tutorial count-ins use it:
// they pace a bar with browser timers that also drive their countdown text,
// so like notes each click is a discrete event with its own route, not a
// debounced parameter. The metronome proper runs in the engine
// (metronomeHandler).
func (srv *Server) clickHandler(ctx rweb.Context) error {
	req, err := decodeBody[clickReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	srv.engine.TriggerClick(req.Accent)
	return ok(ctx)
}

// metronomeReq changes the metronome. Every field is optional and a post
// carries only what the player changed: a toggle sends on, a BPM edit bpm,
// a meter pick beats. Partial on purpose. With the whole state in every
// post, two posts in flight together (a BPM commit and a meter pick) could
// land in either order and the later one would put back the value the
// earlier one changed; and a tab that missed another tab's "off" (hidden,
// its stream closed) would switch the metronome back on with its next
// tempo edit.
type metronomeReq struct {
	On    *bool    `json:"on"`
	BPM   *float64 `json:"bpm"`
	Beats *int     `json:"beats"` // beats per bar
	// Rephase moves the next beat to one beat from now (tap tempo), keeping
	// the bar position. Ignored while the metronome is off.
	Rephase bool `json:"rephase"`
}

// metronomeHandler starts, stops and retunes the engine's beat clock
// (N-021). The engine counts the beats in the audio callback, so spacing is
// sample-exact and nothing here is timing-critical: a tab posts only when
// the player changes something, never per beat.
//
// Changes are pushed to every tab, so the CLICK key, BPM and meter agree
// across tabs: there is one metronome now, not one per tab. metroMu makes
// each post's read-modify-write and its before/after diff one step, so two
// concurrent posts can neither undo each other nor push a stale value.
func (srv *Server) metronomeHandler(ctx rweb.Context) error {
	req, err := decodeBody[metronomeReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	if req.BPM != nil && (math.IsNaN(*req.BPM) || math.IsInf(*req.BPM, 0)) {
		return fail(ctx, serr.New("bpm must be a finite number"), 400)
	}
	// Same meter whitelist as the persisted setting: a pushed value outside
	// the select's options would leave other tabs' selects showing nothing.
	if req.Beats != nil {
		if err := settingValidators["metro.beats"](strconv.Itoa(*req.Beats)); err != nil {
			return fail(ctx, err, 400)
		}
	}

	srv.metroMu.Lock()
	defer srv.metroMu.Unlock()
	before := srv.engine.Metronome()
	st := before
	if req.On != nil {
		st.On = *req.On
	}
	if req.BPM != nil {
		st.BPM = clamp(*req.BPM, audio.MetroMinBPM, audio.MetroMaxBPM)
	}
	if req.Beats != nil {
		st.Beats = *req.Beats
	}
	srv.engine.SetMetronome(st)
	if req.Rephase {
		srv.engine.RephaseMetronome()
	}
	srv.pushCtl(ctx, metroChanges(before, srv.engine.Metronome())...)
	return ok(ctx)
}

// metroChanges lists what a metronome post changed, as pushes. Only the
// changes: a BPM edit must not re-send "on" to a tab that is mid-toggle.
func metroChanges(before, after audio.MetroState) []ctlChange {
	var out []ctlChange
	if before.On != after.On {
		v := 0.0
		if after.On {
			v = 1
		}
		out = append(out, ctlChange{T: "metro", Param: "on", V: v})
	}
	if before.BPM != after.BPM {
		out = append(out, ctlChange{T: "metro", Param: "bpm", V: after.BPM})
	}
	if before.Beats != after.Beats {
		out = append(out, ctlChange{T: "metro", Param: "beats", V: float64(after.Beats)})
	}
	return out
}

// initMetronome loads the saved tempo and meter into the engine's beat clock
// at startup, so the page (rendered from the engine) shows them and the
// first CLICK press already runs at them. The clock starts off. A bad saved
// value falls back to the default: the settings validator should have kept
// it out, but a hand-edited database must not stop the server starting.
func (srv *Server) initMetronome() {
	bpm, err := strconv.ParseFloat(srv.setting("metro.bpm", "120"), 64)
	if err != nil || bpm < audio.MetroMinBPM || bpm > audio.MetroMaxBPM {
		bpm = 120
	}
	beats := 4
	if v := srv.setting("metro.beats", "4"); settingValidators["metro.beats"](v) == nil {
		beats, _ = strconv.Atoi(v)
	}
	srv.engine.SetMetronome(audio.MetroState{On: false, BPM: bpm, Beats: beats})
}

// fmtBPM renders a tempo for the BPM input: whole numbers without a
// decimal point (the saved and tapped tempos always are), anything else as
// typed.
func fmtBPM(bpm float64) string {
	return strconv.FormatFloat(bpm, 'f', -1, 64)
}

// ---- settings ----

type settingReq struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// settingValidators whitelists the keys the client may persist and validates
// each one's value. A generic key-value endpoint without this gate would let
// any POST grow the settings table unboundedly; with it, adding a new
// persisted preference is one entry here plus a client-side save call.
var settingValidators = map[string]func(value string) error{
	"metro.bpm": func(value string) error {
		bpm, err := strconv.Atoi(value)
		if err != nil {
			return serr.Wrap(err, "msg", "bpm must be an integer")
		}
		// Same range the BPM input and the client-side clamp enforce; the
		// server re-checks because the page renders this value back into the
		// input on every load.
		if bpm < 30 || bpm > 300 {
			return serr.New("bpm out of range", "bpm", value)
		}
		return nil
	},
	"metro.beats": func(value string) error {
		// Exact-set membership (not a numeric range) because the value is
		// rendered back as the selected <option> — anything outside the
		// select's option list would silently select nothing on reload.
		switch value {
		case "2", "3", "4", "6":
			return nil
		}
		return serr.New("beats-per-bar not offered by the meter selector", "beats", value)
	},
	"tut.countin": func(value string) error {
		// Booleans persist as "0"/"1" strings — the settings table is TEXT by
		// design (values are read singly by name, never aggregated in SQL).
		switch value {
		case "0", "1":
			return nil
		}
		return serr.New("count-in flag must be 0 or 1", "value", value)
	},
	"tut.rec": func(value string) error {
		// Record lesson passes (N-013); a boolean like tut.countin.
		switch value {
		case "0", "1":
			return nil
		}
		return serr.New("lesson-take flag must be 0 or 1", "value", value)
	},
	"tour.seen": func(value string) error {
		// The catalog version the reader last finished or dismissed (N-027).
		// "0" and "1" are still valid, so values saved while this was a
		// boolean read the same: "1" is the original tour. The ceiling is the
		// running catalog's version: the client only ever posts that, and
		// nothing above it means anything to this build.
		n, err := strconv.Atoi(value)
		if err != nil {
			return serr.Wrap(err, "msg", "tour-seen must be a tour catalog version")
		}
		if n < 0 || n > tour.Version() {
			return serr.New("tour-seen version out of range",
				"value", value, "catalog_version", strconv.Itoa(tour.Version()))
		}
		return nil
	},
}

// tourSeen reads the stored tour.seen setting as a catalog version for the
// page render. Anything unreadable counts as never seen (0), matching the old
// flag, where any value but "1" opened the tour. A version above the running
// catalog's (a database last used by a newer build) is capped to it: that
// reader has seen everything this build can show.
func tourSeen(stored string) int {
	n, err := strconv.Atoi(stored)
	if err != nil || n < 0 {
		return 0
	}
	return min(n, tour.Version())
}

// settingHandler persists one UI preference. Saves are discrete user actions
// (a committed edit or a finished tap run — the client debounces), so like
// tutorial passes each post simply upserts its row.
func (srv *Server) settingHandler(ctx rweb.Context) error {
	req, err := decodeBody[settingReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	validate, known := settingValidators[req.Key]
	if !known {
		return fail(ctx, serr.New("unknown setting key", "key", req.Key), 400)
	}
	if err := validate(req.Value); err != nil {
		return fail(ctx, serr.Wrap(err, "key", req.Key), 400)
	}
	if err := srv.store.SetSetting(req.Key, req.Value); err != nil {
		return fail(ctx, err, 500)
	}
	return ok(ctx)
}

// setting reads one persisted preference for page render, falling back to
// the given default when unset or unreadable — a missing preference must
// never block the mixer page.
func (srv *Server) setting(key, deflt string) string {
	v, found, err := srv.store.GetSetting(key)
	if err != nil {
		logger.LogErr(err, "msg", "reading setting; using default", "key", key)
		return deflt
	}
	if !found {
		return deflt
	}
	return v
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
