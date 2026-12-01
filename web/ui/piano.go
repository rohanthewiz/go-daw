package ui

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/go-daw/audio/source"
	"github.com/rohanthewiz/go-daw/mixer"
)

// PianoPanel is the playable on-screen keyboard docked under the console. It
// renders 25 keys (two octaves plus the top C) as static structure; which
// MIDI notes they map to is client-side state (the octave shift), so keys
// carry a 0-based data-idx and app.js adds the current base note.
//
//	white keys: flex row, equal widths        black keys: absolute overlay
//	┌──┬──┬──┬──┬──┬──┬──┬──┐                     ▄▄  ▄▄     ▄▄  ▄▄  ▄▄
//	│C │D │E │F │G │A │B │C │ ...  + overlay →   │C#││D#│   │F#││G#││A#│
//	└──┴──┴──┴──┴──┴──┴──┴──┘
//
// Blacks are positioned in percentages computed here at render time rather
// than in CSS, so the layout math lives in one place and works for any key
// count without hand-tuned offsets.
type PianoPanel struct {
	Console *mixer.Console
}

const pianoKeyCount = 25 // two octaves + top C

// pianoHints maps key index → computer-keyboard character, the classic
// tracker/DAW layout: home row = white keys, row above = black keys.
var pianoHints = []string{
	"a", "w", "s", "e", "d", "f", "t", "g", "y", "h", "u", "j", // first octave
	"k", "o", "l", "p", ";", // into the second octave
}

// velCurve is one choice in the piano's velocity-curve select. A curve
// reshapes a normalized strike velocity v (0..1) on its way to the synth:
//
//	out = v^Gamma    Gamma 1 = linear, < 1 = soft, > 1 = hard
//	out = Fixed      when Fixed > 0, touch is ignored entirely
//
// A power curve keeps both endpoints pinned (0→0, 1→1), so changing curve
// never alters the loudest note, only how much effort it takes to get there:
//
//	v      linear   soft (v^0.6)   hard (v^1.7)
//	0.25   0.25     0.44           0.09
//	0.50   0.50     0.66           0.31
//	0.75   0.75     0.84           0.61
//
// The table lives here, not in app.js: each <option> carries its Gamma or
// Fixed as a data attribute and the client only evaluates the selected one,
// so the curves are defined once and pinned by a Go test.
//
// The curve itself is applied in the browser, not the server, because it
// describes the player and their controller (a stiff keybed wants Soft, a
// heavy hand wants Hard), which is per-browser state like the MIDI device
// pick. The note API stays a plain linear 0..1.
type velCurve struct {
	Key   string  // stable option value; app.js persists it in localStorage
	Label string  // text shown in the select
	Gamma float64 // exponent for a shaped curve; ignored when Fixed > 0
	Fixed float64 // constant velocity 0..1; 0 means "shape, don't fix"
}

// velCurves lists the choices in display order. The first entry is the
// default when nothing (or an unknown key) is stored, and it must stay linear
// so a fresh browser plays exactly as the piano did before curves existed.
// Fixed 0.8 matches the computer keyboard's constant strike, so "fixed" makes
// every input route sound alike.
var velCurves = []velCurve{
	{Key: "linear", Label: "Vel: linear", Gamma: 1},
	{Key: "soft", Label: "Vel: soft", Gamma: 0.6},
	{Key: "hard", Label: "Vel: hard", Gamma: 1.7},
	{Key: "fixed", Label: "Vel: fixed", Fixed: 0.8},
}

// isBlackKey reports whether a semitone offset from C is a black key.
func isBlackKey(semitone int) bool {
	switch semitone % 12 {
	case 1, 3, 6, 8, 10: // C# D# F# G# A#
		return true
	}
	return false
}

func (pp PianoPanel) Render(b *element.Builder) (x any) {
	// Preselect the first channel already running a playable instrument
	// (additive synth or SoundFont — anything implementing NotePlayer) so the
	// piano works immediately; other channels are offered but flagged, since
	// choosing one installs a synth on it (handled in app.js).
	selectedID := 0
	for _, ch := range pp.Console.Channels {
		if _, playable := ch.Source().(source.NotePlayer); playable {
			selectedID = ch.ID
			break
		}
	}

	b.DivClass("piano", "id", "piano").R(
		b.DivClass("piano-head").R(
			b.SpanClass("piano-title").T("Piano"),
			b.Label().T("Ch"),
			b.Select("id", "piano-channel").R(
				b.Wrap(func() {
					for _, ch := range pp.Console.Channels {
						_, playable := ch.Source().(source.NotePlayer)
						label := strconv.Itoa(ch.ID) + " · " + esc(ch.Name())
						attrs := []string{"value", strconv.Itoa(ch.ID)}
						if playable {
							attrs = append(attrs, "data-synth", "1")
						} else {
							label += " (→ synth)"
						}
						if ch.ID == selectedID {
							attrs = append(attrs, "selected", "selected")
						}
						b.Option(attrs...).T(label)
					}
				}),
			),
			b.Button("id", "piano-oct-down", "title", "Octave down (Z)").T("−"),
			b.SpanClass("piano-oct", "id", "piano-oct").T("C4"),
			b.Button("id", "piano-oct-up", "title", "Octave up (X)").T("+"),
			// Web MIDI shell: device enumeration and permission live entirely
			// in the browser, so the server can only render an empty select
			// plus a status dot. app.js fills the list (and re-fills it on
			// hot-plug), or hides the whole box where Web MIDI is unsupported.
			b.SpanClass("midi-box", "id", "midi-box").R(
				b.SpanClass("midi-dot", "id", "midi-dot", "title", "MIDI input status").T("●"),
				b.Select("id", "midi-in", "title", "MIDI input device").R(
					b.Option("value", "").T("MIDI: none"),
				),
			),
			// Velocity curve. Sits outside midi-box on purpose: it shapes the
			// on-screen keys' strike height too, and midi-box is hidden
			// wherever Web MIDI is unsupported. app.js restores the saved
			// choice on load; the server always renders the linear default.
			b.Select("id", "vel-curve", "title",
				"Velocity curve: Soft = light touch plays louder · Hard = dig in for full level · Fixed = ignore touch").R(
				b.Wrap(func() {
					for _, c := range velCurves {
						b.Option(velCurveAttrs(c)...).T(c.Label)
					}
				}),
			),
			b.SpanClass("piano-hint").T("Play: A S D F … (W E T Y U for sharps) · Z/X octave · Space sustain · click or drag"),
		),
		// data-drum-names carries the percussion key map (N-018) as JSON,
		// keyed by MIDI note; app.js labels the keys from it whenever the
		// piano's channel is a SoundFont in drums mode, and re-labels on
		// octave and channel changes. Data, not markup, because which note a
		// key plays depends on the octave the player has shifted to.
		b.DivClass("piano-keys", "id", "piano-keys", "data-drum-names", esc(drumNamesJSON())).R(
			b.Wrap(func() {
				// 15 white keys share the width; blacks sit on the seams at
				// ~62% of a white key's width, like the real proportions.
				const whiteCount = 15
				whiteW := 100.0 / whiteCount
				blackW := whiteW * 0.62

				// Pass 1: white keys in normal flex flow.
				for s := range pianoKeyCount {
					if isBlackKey(s) {
						continue
					}
					b.DivClass("piano-key white", "data-idx", strconv.Itoa(s)).R(
						pianoHintSpan(b, s),
					)
				}
				// Pass 2: black keys as an absolute overlay, each centered on
				// the boundary after its preceding white key.
				whites := 0
				for s := range pianoKeyCount {
					if !isBlackKey(s) {
						whites++
						continue
					}
					left := float64(whites)*whiteW - blackW/2
					b.DivClass("piano-key black", "data-idx", strconv.Itoa(s),
						"style", fmt.Sprintf("left:%.3f%%;width:%.3f%%", left, blackW)).R(
						pianoHintSpan(b, s),
					)
				}
			}),
		),
	)
	return
}

// velCurveAttrs renders one curve as <option> attributes. Exactly one of
// data-fixed / data-gamma is emitted, so app.js can branch on the presence
// of data-fixed without also checking for a zero sentinel.
func velCurveAttrs(c velCurve) []string {
	attrs := []string{"value", c.Key}
	if c.Fixed > 0 {
		return append(attrs, "data-fixed", strconv.FormatFloat(c.Fixed, 'g', -1, 64))
	}
	return append(attrs, "data-gamma", strconv.FormatFloat(c.Gamma, 'g', -1, 64))
}

func pianoHintSpan(b *element.Builder, idx int) (x any) {
	if idx < len(pianoHints) {
		b.SpanClass("key-hint").T(pianoHints[idx])
	}
	return
}

// drumNamesJSON encodes gmDrumNotes for the piano's data attribute.
func drumNamesJSON() string {
	out, err := json.Marshal(gmDrumNotes) // int keys encode as strings, sorted
	if err != nil {
		return "{}" // a map of string values can't fail; labels just stay off
	}
	return string(out)
}
