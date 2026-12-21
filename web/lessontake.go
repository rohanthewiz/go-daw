package web

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rohanthewiz/go-daw/audio"
	"github.com/rohanthewiz/go-daw/audio/source"
	"github.com/rohanthewiz/go-daw/record"
	"github.com/rohanthewiz/go-daw/tutorial"
	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/rweb"
	"github.com/rohanthewiz/serr"
)

// Lesson takes (N-013): with the tutorial's Rec box checked, a lesson pass
// is recorded as it is played, from the moment the lesson arms until just
// after its last step:
//
//	tab: Start ─ count-in ─► POST take/start {lesson, ch} ──► {id}
//	                              │
//	                              ├─ engine.StartRecordingNamed("lesson-<slug>")   the existing
//	                              │    master-bus recorder → recordings/<stem>.wav
//	                              └─ srv.take = {rec, NoteLog for ch}
//
//	notes/pedal on ch (socket or POST) ─► applyNote/applyPedal ─► take.log
//
//	tab: last step + tail, Stop, another lesson ─► POST take/stop {id}
//	REC pressed during the pass ─► recordStopHandler
//	        both ─► stop the take's recorder, write recordings/<stem>.mid
//
// The WAV holds the mix as heard; the .mid holds the same pass as notes,
// in the tempo and meter it was counted in at, so it can be played back on
// a MIDI-player channel (recordings/ is a MIDI root) or opened in a DAW.
//
// The take is the engine's one recorder, so REC lights in every tab while a
// pass records and pressing it ends the take like any other; the .mid is
// still written then (recordStopHandler). A lesson take cannot start while
// REC is already running: the pass is in that take already.
//
// Capture is server-side rather than a list the tab posts at the end: every
// input route already arrives here (on-screen keys, computer keys and Web
// MIDI over the play socket or POST), the stamps match the WAV (both are
// what the synth got, when it got it), and a tab that closes mid-pass
// loses nothing.
//
// What is not captured: program, drum-kit or source changes made mid-pass
// (the .mid carries the program at the start), and notes played before the
// take started (their releases are dropped; see record.encodeSMF).

// lessonTake is the pass being recorded. id lets a tab stop only the take
// it started: a second tab's take/start is refused while one runs, and its
// later take/stop must not end the first tab's take.
type lessonTake struct {
	id     uint64
	rec    *record.Recorder
	log    *record.NoteLog
	ch     int    // mixer channel whose notes are captured
	lesson string // catalog name, for the log line
}

type takeStartReq struct {
	Lesson string `json:"lesson"` // catalog name (tutorial.Find)
	Ch     int    `json:"ch"`     // mixer channel the piano plays
}

type takeStopReq struct {
	ID uint64 `json:"id"` // from take/start's answer
}

// takeStartHandler starts recording a lesson pass. 409 when a take is
// already recording (REC, or a pass in another tab); the tab says this pass
// isn't recorded on its own and plays on.
func (srv *Server) takeStartHandler(ctx rweb.Context) error {
	req, err := decodeBody[takeStartReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	lesson, found := tutorial.Find(req.Lesson)
	if !found {
		return fail(ctx, serr.New("unknown lesson", "lesson", req.Lesson), 400)
	}
	ch, err := srv.channelByID(req.Ch)
	if err != nil {
		return fail(ctx, err, 400)
	}

	srv.takeMu.Lock()
	defer srv.takeMu.Unlock()
	// A take whose recorder something else stopped without finishing it
	// (none of today's paths do; this keeps a future one from stranding
	// its .mid) is finished before the slot is reused.
	if old := srv.take.Load(); old != nil && srv.engine.Recorder() != old.rec {
		srv.engine.StopRecordingIf(old.rec)
		srv.finishTake(old, map[string]any{})
	}
	if srv.engine.Recorder() != nil {
		return fail(ctx, serr.New("a take is already recording (REC is lit), so this pass is in that one"), 409)
	}
	rec, err := srv.engine.StartRecordingNamed("lesson-" + lesson.Slug())
	if err != nil {
		return fail(ctx, err, 409)
	}
	srv.takeSeq++
	t := &lessonTake{
		id:     srv.takeSeq,
		rec:    rec,
		log:    record.NewNoteLog(takeInfo(lesson, ch.Source(), srv.engine.Metronome())),
		ch:     ch.ID,
		lesson: lesson.Name,
	}
	srv.take.Store(t)
	logger.Info("Lesson take started", "lesson", lesson.Name, "channel", strconv.Itoa(ch.ID), "path", rec.Path())
	return ctx.WriteJSON(map[string]any{"id": t.id, "path": rec.Path()})
}

// takeStopHandler ends the tab's take, if it is still running, and reports
// it the way record/stop does, plus the .mid. Idempotent: a take REC
// already ended, or an id that isn't the running take's, answers
// {"stopped": false} with 200, since the tab only wanted it stopped.
//
// A pass in which nothing was played (Start, then Stop or another lesson
// before the first key) is deleted rather than kept: with Rec left on, every
// false start would otherwise leave a silent WAV in the folder. That rule
// is this route's only; a take ended with REC is kept as REC always keeps
// takes.
func (srv *Server) takeStopHandler(ctx rweb.Context) error {
	req, err := decodeBody[takeStopReq](ctx)
	if err != nil {
		return fail(ctx, err, 400)
	}
	srv.takeMu.Lock()
	defer srv.takeMu.Unlock()
	t := srv.take.Load()
	if t == nil || t.id != req.ID {
		return ctx.WriteJSON(map[string]any{"stopped": false})
	}
	srv.engine.StopRecordingIf(t.rec)
	resp := map[string]any{"stopped": true}
	if t.log.Notes() == 0 {
		srv.take.CompareAndSwap(t, nil)
		if err := os.Remove(t.rec.Path()); err != nil && !os.IsNotExist(err) {
			logger.LogErr(serr.Wrap(err, "path", t.rec.Path()), "msg", "removing empty lesson take")
		}
		logger.Info("Lesson take discarded (nothing played)", "lesson", t.lesson)
		resp["discarded"] = true
		return ctx.WriteJSON(resp)
	}
	resp["path"] = t.rec.Path()
	resp["seconds"] = t.rec.Seconds()
	if d := t.rec.Dropped(); d > 0 {
		resp["dropped"] = d
	}
	if werr := t.rec.Err(); werr != nil {
		resp["error"] = werr.Error()
	}
	srv.finishTake(t, resp)
	return ctx.WriteJSON(resp)
}

// finishTake clears the take and writes its .mid beside the (already
// stopped) WAV, adding what the tab reports to resp: "midi" (the path) or
// "midiError", and "notes". The .mid ends where the WAV does, so the two
// files run equally long. Caller holds takeMu.
func (srv *Server) finishTake(t *lessonTake, resp map[string]any) {
	srv.take.CompareAndSwap(t, nil)
	wav := t.rec.Path()
	mid := strings.TrimSuffix(wav, filepath.Ext(wav)) + ".mid"
	end := time.Duration(t.rec.Seconds() * float64(time.Second))
	resp["notes"] = t.log.Notes()
	if err := t.log.WriteFile(mid, end); err != nil {
		logger.LogErr(err, "msg", "writing lesson take MIDI")
		resp["midiError"] = err.Error()
		return
	}
	resp["midi"] = mid
	if d := t.log.Dropped(); d > 0 {
		logger.Info("Lesson take MIDI was full; later events not written", "dropped", strconv.Itoa(d))
	}
	logger.Info("Lesson take saved", "lesson", t.lesson, "wav", wav, "midi", mid,
		"notes", strconv.Itoa(t.log.Notes()))
}

// captureNote logs a played note into the running take, if it is on the
// take's channel. Called from applyNote after the synth has the note, so
// the stamp is when it sounded. The pointer load is the whole cost when no
// take runs, which is nearly always.
func (srv *Server) captureNote(chID int, req noteReq) {
	if t := srv.take.Load(); t != nil && t.ch == chID {
		t.log.Note(req.Note, req.Velocity, req.On)
	}
}

// capturePedal is captureNote for the sustain pedal.
func (srv *Server) capturePedal(chID int, down bool) {
	if t := srv.take.Load(); t != nil && t.ch == chID {
		t.log.Pedal(down)
	}
}

// takeInfo is the .mid's header for a pass: the lesson's name, the
// metronome's tempo and meter (the count-in's pace, which the player was
// following), and where the notes go on playback. A SoundFont channel's
// program rides along, and in drums mode the notes go to channel 10 (9 from
// zero) with the kit as its program, as SFSynth itself plays them, so the
// MIDI player sounds the pass on the instrument it was played on. Any other
// source (the additive synth) has no GM program; the file then names none
// and players use their default, a piano.
func takeInfo(lesson tutorial.Lesson, src source.Source, m audio.MetroState) record.SMFInfo {
	info := record.SMFInfo{Name: lesson.Name, BPM: m.BPM, Beats: m.Beats, Program: -1}
	if sf, isSF := src.(*source.SFSynth); isSF {
		if sf.Drums() {
			info.Channel = 9
			info.Program = sf.DrumKit()
		} else {
			info.Program = sf.Program()
		}
	}
	return info
}
