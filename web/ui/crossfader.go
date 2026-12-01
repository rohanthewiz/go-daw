package ui

import (
	"strconv"
	"strings"

	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/go-daw/mixer"
)

// crossFaderModule is the plugin's registry name (plugins/src/cross_fader).
const crossFaderModule = "cross_fader"

// CrossfaderPanel is the dedicated crossfader (N-026): one big horizontal
// fader, DJ-mixer style, for the position every cross_fader insert shares.
// Without it the crossfade lived only in the auto-generated module slider
// on each channel, a 100px slot buried in the Modules section of whichever
// strip you happened to scroll to.
//
//	┌ X-FADE ─────────────────────────────────────────────────────┐
//	│ A  Ch 1, Ch 2   ═══════════▐█▌═══════════════   Piano  B    │
//	└─────────────────────────────────────────────────────────────┘
//
// It renders only while some channel has a cross_fader insert (adding or
// removing one reloads the page). The fader is a second view of the first
// instance's "position" param: it carries the same data-target/id/mid/param
// attributes as that strip slider, so app.js posts it through sendParam and
// keeps it in step through the same pushes (the position is shared, so any
// instance would do). The A and B ends list which channels ride each side,
// from each instance's own Side param; app.js re-reads them when a Side
// slider moves.
type CrossfaderPanel struct {
	Console *mixer.Console
}

func (p CrossfaderPanel) Render(b *element.Builder) (x any) {
	type inst struct {
		ch   *mixer.Channel
		idx  int
		mid  uint64
		side float64
	}
	var all []inst
	for _, ch := range p.Console.Channels {
		mods, mids := ch.ModulesWithIDs()
		for i, m := range mods {
			if m.Name() == crossFaderModule {
				all = append(all, inst{ch, i, mids[i], m.GetParam("side")})
			}
		}
	}
	if len(all) == 0 {
		return
	}
	first := all[0]
	pos := first.ch.Modules()[first.idx].GetParam("position")

	var sideA, sideB []string
	for _, in := range all {
		name := esc(in.ch.Name())
		if in.side >= 0.5 {
			sideB = append(sideB, name)
		} else {
			sideA = append(sideA, name)
		}
	}
	names := func(list []string) string {
		if len(list) == 0 {
			return "—"
		}
		return strings.Join(list, ", ")
	}

	b.DivClass("xfade", "id", "xfade").R(
		b.SpanClass("xf-title").T("X-Fade"),
		b.DivClass("xf-end xf-a").R(
			b.SpanClass("xf-tag").T("A"),
			b.SpanClass("xf-names", "id", "xf-a").T(names(sideA)),
		),
		b.InputClass("xfader", "type", "range",
			"min", "0", "max", "1", "step", "any",
			"value", strconv.FormatFloat(pos, 'f', 4, 64),
			"style", fillStyle(pos, 0, 1),
			"data-target", "mod",
			"data-id", strconv.Itoa(first.ch.ID),
			"data-idx", strconv.Itoa(first.idx),
			"data-mid", strconv.FormatUint(first.mid, 10),
			"data-param", "position",
			"aria-label", "Crossfader, A to B",
			"aria-valuetext", valueText(pos, "position", ""),
		).R(),
		b.DivClass("xf-end xf-b").R(
			b.SpanClass("xf-names", "id", "xf-b").T(names(sideB)),
			b.SpanClass("xf-tag").T("B"),
		),
	)
	return
}
