package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rohanthewiz/element"
)

// Fader travel, shared by channels, groups and the master. The scale marks
// below are positioned from these bounds, so the three numbers stay in step.
const (
	faderMinDB = -60.0
	faderMaxDB = 12.0
)

// faderMarks are the dB legends printed alongside the fader slot, top down.
// Spacing thins out toward the bottom exactly as on a console: the working
// range around unity gets the resolution, the last 20 dB of travel does not.
var faderMarks = []float64{12, 5, 0, -5, -10, -20, -40, -60}

// faderDeck renders the bottom of a strip — the LED gain readout, the fader in
// its slot with a dB scale, and the level meter:
//
//	┌──────── fader-row ────────┐
//	│ ┌ wrap ┐  ┌scale┐  ┌meter┐│
//	│ │ +0.0 │  │  12 │  │▓▓▓▓▓││   LED readout sits above the cap, as on the
//	│ │  ▓▓  │  │   5 │  │▓▓▓▓▓││   Ui24R strip; the scale column is shared
//	│ │  ██  │  │   0 │  │▓▓▓▓▓││   between the fader and the meter so both
//	│ │  ▓▓  │  │  -5 │  │░░░░░││   read against the same numbers.
//	│ └──────┘  └─────┘  └─────┘│
//	└───────────────────────────┘
//
// The .fader-row / .fader-wrap / .readout class names are load-bearing: the
// tour spotlights .fader-row, and app.js finds the readout by walking up to
// .fader-wrap.
func faderDeck(b *element.Builder, target, id string, gainDB float64, meterKey string) (x any) {
	b.DivClass("fader-row").R(
		b.DivClass("fader-wrap").R(
			b.SpanClass("readout fader-readout").T(readoutText(gainDB, "gain")),
			b.InputClass("fader", "type", "range",
				"data-target", target, "data-id", id, "data-param", "gain",
				// Accessible name and spoken value (N-044); see ariaName.
				"aria-label", faderName(target, id),
				"aria-valuetext", valueText(gainDB, "gain", ""),
				"min", fmtF(faderMinDB), "max", fmtF(faderMaxDB), "step", "0.1",
				"value", fmt.Sprintf("%.1f", gainDB),
				"style", fillStyle(gainDB, faderMinDB, faderMaxDB),
			).R(),
		),
		faderScale(b),
		meterHTML(b, meterKey),
	)
	return
}

// faderScale draws the dB legend column. Each mark is absolutely positioned by
// its share of the fader's travel, so the print always lines up with the slot
// whatever height the strip ends up at.
func faderScale(b *element.Builder) (x any) {
	b.DivClass("fader-scale").R(
		b.Wrap(func() {
			for _, db := range faderMarks {
				pct := (db - faderMinDB) / (faderMaxDB - faderMinDB) * 100
				label := strconv.FormatFloat(db, 'f', -1, 64)
				if db > 0 {
					label = "+" + label
				}
				b.SpanClass("fader-mark", "style", fmt.Sprintf("bottom:%.2f%%", pct)).T(label)
			}
		}),
	)
	return
}

// meterHTML renders the vertical meter track for a bus key ("ch-3", "grp-1",
// "master"): an RMS fill bar plus a peak tick, both driven by SSE. The LED
// segmentation is a mask in the stylesheet rather than markup, so the paint
// path stays a single style.height write per frame.
//
// The clip LED (N-029) is the meter's top segment: dark until the strip
// reaches full scale, then lit red until someone clears it. It latches in
// the browser from the clip count each SSE frame carries, because the
// decaying peak can't show a short over. It is a button so the latch can be
// cleared from the keyboard; clicking anywhere on the meter clears it too.
func meterHTML(b *element.Builder, key string) (x any) {
	b.DivClass("meter", "data-meter", key).R(
		b.DivClass("meter-rms").R(),
		b.DivClass("meter-peak").R(),
		b.ButtonClass("clip-led", "type", "button", "data-meter", key,
			"title", "Clip: lights at 0 dBFS and stays lit until clicked",
			"aria-label", "Clear clip indicator, "+meterName(key)).R(),
	)
	return
}

// meterName turns a meter key into words for the clip LED's label:
// "ch-3" → "channel 3", "grp-1" → "group 1", "master" → "master".
func meterName(key string) string {
	switch {
	case strings.HasPrefix(key, "ch-"):
		return "channel " + key[3:]
	case strings.HasPrefix(key, "grp-"):
		return "group " + key[4:]
	}
	return key
}

// faderName is a fader's accessible name: "Channel 3 fader", "Group 1
// fader", "Master fader" (N-044).
func faderName(target, id string) string {
	switch target {
	case "ch":
		return "Channel " + id + " fader"
	case "grp":
		return "Group " + id + " fader"
	}
	return "Master fader"
}

// pressedAttrs renders a latching key's state: data-on drives the lamp
// styling, aria-pressed tells assistive tech it is a toggle and which way it
// is set (N-044). app.js keeps both in step through setPressed.
func pressedAttrs(on bool) []string {
	if on {
		return []string{"data-on", "1", "aria-pressed", "true"}
	}
	return []string{"aria-pressed", "false"}
}
