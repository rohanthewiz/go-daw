package ui

import (
	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/go-daw/mixer"
	"github.com/rohanthewiz/go-daw/module"
	"github.com/rohanthewiz/go-daw/store"
)

// PageData carries everything the mixer page needs at render time.
type PageData struct {
	Console    *mixer.Console
	Scenes     []store.SceneInfo
	Recording  bool
	Duplex     bool
	Soundbanks []string // .sf2 paths offered in each channel's sfont selector
	MidiFiles  []string // .mid paths offered in each channel's midi selector
	WavFiles   []string // .wav paths (samples, then recordings) for the wav selector
	MetroOn    bool     // the engine's metronome is running (N-021)
	MetroBPM   string   // metronome tempo, from the engine (loaded from settings at startup)
	MetroBeats string   // beats-per-bar, from the engine, always an offered meter
	TutCountIn bool     // persisted tutorial count-in preference (default on)
	TutRec     bool     // persisted "record lesson passes" preference (default off, N-013)
	// Tour catalog versions (N-027): TourSeen is the version the reader last
	// finished or dismissed (0 = never opened), TourVersion the current one.
	// The gap between them is what the tour opens itself to show.
	TourSeen    int
	TourVersion int
}

// MixerPage renders the complete console HTML document. The page is fully
// server-rendered from live mixer state — after structural changes (add
// module, change source, recall scene) the client simply reloads, which
// keeps the client JS small and the server the single source of truth.
func MixerPage(d PageData) string {
	b := element.NewBuilder()
	moduleNames := module.Available()

	b.Html().R(
		b.Head().R(
			b.Title().T("go-daw mixer"),
			b.Meta("charset", "utf-8").R(),
			b.Meta("name", "viewport", "content", "width=device-width, initial-scale=1").R(),
			b.Link("rel", "stylesheet", "href", "/styles.css").R(),
		),
		b.Body().R(
			element.RenderComponents(b, TransportBar{
				Recording:  d.Recording,
				Scenes:     d.Scenes,
				Duplex:     d.Duplex,
				MetroOn:    d.MetroOn,
				MetroBPM:   d.MetroBPM,
				MetroBeats: d.MetroBeats,
				Soloing:    d.Console.AnySolo(),
			}),

			b.DivClass("console").R(
				b.DivClass("channels").R(
					b.Wrap(func() {
						for _, ch := range d.Console.Channels {
							element.RenderComponents(b, ChannelStrip{
								Ch:          ch,
								GroupCount:  len(d.Console.Groups),
								ModuleNames: moduleNames,
								Duplex:      d.Duplex,
								Soundbanks:  d.Soundbanks,
								MidiFiles:   d.MidiFiles,
								WavFiles:    d.WavFiles,
							})
						}
					}),
				),
				b.DivClass("buses").R(
					b.Wrap(func() {
						for _, g := range d.Console.Groups {
							element.RenderComponents(b, GroupStrip{Grp: g})
						}
					}),
					element.RenderComponents(b, MasterStrip{M: d.Console.Master}),
				),
			),

			// Only renders while a cross_fader insert exists (N-026).
			element.RenderComponents(b, CrossfaderPanel{Console: d.Console}),
			element.RenderComponents(b, PianoPanel{Console: d.Console}),
			element.RenderComponents(b, TutorialPanel{CountIn: d.TutCountIn, Rec: d.TutRec}),

			// Last in the body so the overlay stacks above every panel it
			// spotlights without needing to out-bid anything on z-index.
			element.RenderComponents(b, TourOverlay{Seen: d.TourSeen, Version: d.TourVersion}),

			b.Script("src", "/assets/app.js").R(),
		),
	)
	return b.String()
}
