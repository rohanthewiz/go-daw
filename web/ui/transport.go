package ui

import (
	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/go-daw/store"
)

// TransportBar renders the top bar: record control, elapsed time, scene
// memory (save/recall/delete), and a connection indicator fed by SSE.
type TransportBar struct {
	Recording  bool
	Scenes     []store.SceneInfo
	Duplex     bool
	MetroOn    bool   // the engine's metronome is running: CLICK renders lit
	MetroBPM   string // tempo rendered into the BPM input
	MetroBeats string // beats-per-bar; selects the matching meter option
	Soloing    bool   // any channel soloed: the monitor is on the solo bus (N-033)
}

// Render satisfies element.Component.
func (t TransportBar) Render(b *element.Builder) (x any) {
	b.DivClass("transport").R(
		b.DivClass("brand").T("go-daw"),

		// Next to the brand rather than tucked beside the status dot: on a
		// first launch this is the control that should be easiest to find.
		b.ButtonClass("tour-btn", "id", "tour-btn",
			"title", "Guided tour of the console").T("◈ Tour"),

		b.Wrap(func() {
			attrs := []string{"id", "rec-btn",
				"title", "Record · starts after a one-bar count-in (press again to abort, shift-click to skip the count-in)"}
			attrs = append(attrs, pressedAttrs(t.Recording)...)
			b.ButtonClass("rec-btn", attrs...).T("● REC")
		}),
		b.SpanClass("rec-time", "id", "rec-time").T(""),

		// Metronome: the engine counts the beats in the audio callback
		// (N-021) and renders the tick into the monitor path only, so the
		// click is never printed to a recording; app.js only starts, stops
		// and retunes it through /api/metronome. Rendered as plain controls
		// with ids (not data-param) so the generic parameter dispatcher
		// leaves them alone. The key renders lit when the engine's
		// metronome is already running, since a reload no longer stops it.
		b.DivClass("metro-box").R(
			b.Wrap(func() {
				attrs := []string{"id", "metro-btn",
					"title", "Metronome on/off · tap 3+ times to set tempo"}
				attrs = append(attrs, pressedAttrs(t.MetroOn)...)
				b.ButtonClass("metro-btn", attrs...).T("◆ CLICK")
			}),
			// The BPM is rendered server-side (not fetched after load) so
			// the input never flashes a default before settling — the same
			// single-source-of-truth render the rest of the page uses.
			b.Input("type", "number", "id", "metro-bpm",
				"min", "30", "max", "300", "step", "1", "value", t.MetroBPM,
				"title", "Beats per minute").R(),
			b.SpanClass("metro-label").T("bpm"),
			// Meter options as data so the persisted selection is one loop —
			// the settings validator whitelists these same values; keep the
			// two lists in step when adding a meter.
			b.Select("id", "metro-beats", "title", "Beats per bar").R(
				b.Wrap(func() {
					meters := []struct{ value, label string }{
						{"2", "2/4"}, {"3", "3/4"}, {"4", "4/4"}, {"6", "6/8"},
					}
					for _, m := range meters {
						attrs := []string{"value", m.value}
						if m.value == t.MetroBeats {
							attrs = append(attrs, "selected", "selected")
						}
						b.Option(attrs...).T(m.label)
					}
				}),
			),
		),

		b.DivClass("scene-box").R(
			b.Input("type", "text", "id", "scene-name", "placeholder", "scene name").R(),
			b.Button("id", "scene-save").T("Save"),
			b.Select("id", "scene-list").R(
				b.Wrap(func() {
					b.Option("value", "").T("scenes…")
					for _, s := range t.Scenes {
						b.Option("value", esc(s.Name)).T(esc(s.Name))
					}
				}),
			),
			b.Button("id", "scene-recall").T("Recall"),
			b.ButtonClass("danger", "id", "scene-delete").T("Delete"),
		),

		b.Wrap(func() {
			if !t.Duplex {
				b.SpanClass("badge warn").T("playback-only")
			}
		}),
		// Solo indicator and clear-all key (N-033). Lit while any channel is
		// soloed, because then the speakers are not playing the mix (the
		// solo bus replaces it on the monitor output) and that should never
		// be easy to miss; pressing it clears every solo at once, the way a
		// desk's "clear solo" works. app.js keeps it in step with the strips.
		b.Wrap(func() {
			attrs := []string{"id", "solo-clear", "aria-label", "Clear all solos",
				"title", "Solo active: the speakers play the soloed channels, not the mix. Click to clear all solos."}
			attrs = append(attrs, pressedAttrs(t.Soloing)...)
			b.ButtonClass("solo-clear", attrs...).T("Solo")
		}),
		// Master meter and clock (N-030), the Ui24R TOPNAV pair: the
		// transport bar is sticky, so the mix level and the time stay in
		// view while the strips scroll. The meter repeats the master
		// strip's levels (L and R rows from the same SSE frame) and its clip
		// latch; it is decorative to assistive tech, which has the master
		// strip's own meter and fader. The clock is filled by app.js.
		b.DivClass("top-meter", "data-meter", "top-master", "title", "Master level (L / R)", "aria-hidden", "true").R(
			b.Wrap(func() {
				for _, side := range []string{"l", "r"} {
					b.DivClass("tm-row", "data-side", side).R(
						b.DivClass("tm-rms").R(),
						b.DivClass("tm-peak").R(),
					)
				}
			}),
			b.DivClass("tm-clip").R(),
		),
		b.Time("class", "top-clock", "id", "top-clock", "title", "Local time").R(),
		b.SpanClass("conn-dot", "id", "conn-dot", "title", "meter stream").T("●"),
	)
	return
}
