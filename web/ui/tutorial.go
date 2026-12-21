package ui

import (
	"strconv"

	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/go-daw/tutorial"
)

// TutorialPanel is the guided-lesson strip docked under the piano. The server
// renders only the shell (lesson picker + empty progress strip) because all
// tutorial behavior is interaction state: app.js fetches the step data from
// /api/lessons, paints amber guide rings on the piano keys, checks played
// notes from every input route (mouse, computer keyboard, MIDI), and drives
// the Listen demo through the same note API as live play.
//
//	┌ TUTORIAL  [lesson ▾] [Start] [Listen] [Stop] [✓ Count-in] [● Rec]  3/14 · 1 missed   desc ┐
//	│ (C)(C)(G)(G)(A)(A)(G)(F)(F)(E)(E)(D)(D)(C)   ← step chips, scrolls                       │
//	└────────────────────────────────────────────────────────────────────────────────────────────┘
type TutorialPanel struct {
	CountIn bool // render the count-in toggle checked (persisted preference)
	Rec     bool // render the lesson-take toggle checked (persisted preference, N-013)
}

func (tp TutorialPanel) Render(b *element.Builder) (x any) {
	b.DivClass("tutorial", "id", "tutorial").R(
		b.DivClass("tut-head").R(
			b.SpanClass("tut-title").T("Tutorial"),
			b.Select("id", "tut-lesson", "title", "Choose a lesson").R(
				b.Wrap(func() {
					// Options carry the catalog index; the client resolves the
					// index against the JSON it fetched, so the two views can
					// never disagree about which lesson is which.
					for i, l := range tutorial.Lessons() {
						b.Option("value", strconv.Itoa(i)).T(l.Name)
					}
				}),
			),
			b.Button("id", "tut-start", "title", "Begin the lesson").T("Start"),
			b.Button("id", "tut-demo", "title", "Hear the lesson played on the synth").T("Listen"),
			b.Button("id", "tut-stop", "title", "Stop the lesson or demo").T("Stop"),
			// The persisted state renders server-side (checked attr) like the
			// metronome inputs, so the toggle never flashes a default; app.js
			// reads it at Start/Listen time and persists changes.
			b.LabelClass("tut-countin", "title",
				"Count in one bar at the metronome tempo and meter before a lesson or demo begins").R(
				b.Wrap(func() {
					attrs := []string{"type", "checkbox", "id", "tut-countin"}
					if tp.CountIn {
						attrs = append(attrs, "checked", "checked")
					}
					b.Input(attrs...).R()
				}),
				b.T("Count-in"),
			),
			// Lesson takes (N-013): while checked, Start records the pass
			// from the moment the lesson arms until just after its last
			// step, as a WAV of the mix (the REC recorder, which lights
			// while it runs) and a .mid of the notes, both in recordings/.
			// Same lamp key as Count-in, lit red like REC. Rendered checked
			// server-side for the same no-flash reason.
			b.LabelClass("tut-countin tut-rec", "title",
				"Record each lesson pass: a WAV of the mix and a MIDI file of your notes, saved in recordings/").R(
				b.Wrap(func() {
					attrs := []string{"type", "checkbox", "id", "tut-rec"}
					if tp.Rec {
						attrs = append(attrs, "checked", "checked")
					}
					b.Input(attrs...).R()
				}),
				b.T("Rec"),
			),
			b.SpanClass("tut-progress", "id", "tut-progress").R(),
			// The record to beat while a lesson runs, and how the run went
			// against it at the end (N-022). Filled by app.js; empty (and
			// hidden) until the lesson has a record or a run finishes.
			b.SpanClass("tut-stats", "id", "tut-stats", "aria-live", "polite").R(),
			b.SpanClass("tut-msg", "id", "tut-msg").R(),
		),
		b.DivClass("tut-strip", "id", "tut-strip").R(),
	)
	return
}
