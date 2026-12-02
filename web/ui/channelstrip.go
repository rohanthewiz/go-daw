package ui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/go-daw/audio/source"
	"github.com/rohanthewiz/go-daw/mixer"
	"github.com/rohanthewiz/go-daw/module"
)

// ChannelStrip renders one input channel. Reading the mixer objects directly
// (rather than mapping through a view-model layer) is safe because Render
// runs on the control plane and every read goes through the same atomic
// cells the HTTP handlers use.
type ChannelStrip struct {
	Ch          *mixer.Channel
	GroupCount  int
	ModuleNames []string
	Duplex      bool
	Soundbanks  []string // .sf2 paths for the sfont source selector
	MidiFiles   []string // .mid paths for the midi source selector
	WavFiles    []string // .wav paths (samples, then recordings) for the wav selector
}

// Render satisfies element.Component.
func (cs ChannelStrip) Render(b *element.Builder) (x any) {
	ch := cs.Ch
	id := ch.ID

	// data-kind drives the colour of the strip's top rail — inputs, buses and
	// the master each get their own, the way a console colour-codes the tape
	// strip above each module.
	b.DivClass("strip", "data-strip", strconv.Itoa(id), "data-kind", "in").R(
		b.DivClass("strip-head").R(
			b.DivClass("strip-no").T(strconv.Itoa(id)),
			b.DivClass("strip-name").T(esc(ch.Name())),
		),

		cs.renderSource(b),

		// Processing sections live in <details> so a strip stays scannable;
		// the browser remembers open state per element while the page lives.
		// data-sect names each one so the tour can address a section by what it
		// is rather than by its position among its siblings — reordering the
		// chain then can't silently re-aim a spotlight at the wrong controls.
		b.DetailsClass("sect", "data-sect", "gate").R(
			b.Summary().T("Gate"),
			toggle(b, "ch", id, "gate.enabled", "On", ch.Gate.Enabled.Load()),
			slider(b, "ch", id, "gate.threshold", "Thresh", -90, 0, 1, ch.Gate.OpenThreshDB.Get(), ""),
			slider(b, "ch", id, "gate.hysteresis", "Hyst", 0, 24, 1, ch.Gate.HysteresisDB.Get(), ""),
			slider(b, "ch", id, "gate.attack", "Atk", 0.1, 100, 0.1, ch.Gate.AttackMs.Get(), "log"),
			slider(b, "ch", id, "gate.hold", "Hold", 0, 1000, 10, ch.Gate.HoldMs.Get(), ""),
			slider(b, "ch", id, "gate.release", "Rel", 1, 2000, 1, ch.Gate.ReleaseMs.Get(), "log"),
		),

		b.DetailsClass("sect", "data-sect", "filters").R(
			b.Summary().T("Filters"),
			toggle(b, "ch", id, "hpf.enabled", "HPF", ch.HPF.Enabled.Load()),
			slider(b, "ch", id, "hpf.freq", "HP Frq", 20, 2000, 1, ch.HPF.Freq.Get(), "log"),
			toggle(b, "ch", id, "lpf.enabled", "LPF", ch.LPF.Enabled.Load()),
			slider(b, "ch", id, "lpf.freq", "LP Frq", 200, 20000, 1, ch.LPF.Freq.Get(), "log"),
		),

		b.DetailsClass("sect", "data-sect", "eq", "open", "open").R(
			b.Summary().T("EQ"),
			b.Wrap(func() {
				for band := 0; band < 3; band++ {
					eq := ch.EQ[band]
					p := "eq" + strconv.Itoa(band+1)
					b.DivClass("eq-band").R(
						b.DivClass("eq-band-head").T([]string{"Low", "Mid", "High"}[band]),
						slider(b, "ch", id, p+".freq", "Frq", 20, 20000, 1, eq.Freq.Get(), "log"),
						slider(b, "ch", id, p+".gain", "Gain", -18, 18, 0.5, eq.GainDB.Get(), ""),
						slider(b, "ch", id, p+".q", "Q", 0.1, 10, 0.1, eq.Q.Get(), "log"),
					)
				}
			}),
		),

		b.DetailsClass("sect", "data-sect", "comp").R(
			b.Summary().T("Comp"),
			toggle(b, "ch", id, "comp.enabled", "On", ch.Comp.Enabled.Load()),
			slider(b, "ch", id, "comp.threshold", "Thresh", -60, 0, 1, ch.Comp.ThresholdDB.Get(), ""),
			slider(b, "ch", id, "comp.ratio", "Ratio", 1, 20, 0.5, ch.Comp.Ratio.Get(), ""),
			slider(b, "ch", id, "comp.knee", "Knee", 0, 24, 1, ch.Comp.KneeDB.Get(), ""),
			slider(b, "ch", id, "comp.attack", "Atk", 0.1, 200, 0.1, ch.Comp.AttackMs.Get(), "log"),
			slider(b, "ch", id, "comp.release", "Rel", 5, 2000, 5, ch.Comp.ReleaseMs.Get(), "log"),
			slider(b, "ch", id, "comp.makeup", "Makeup", 0, 24, 0.5, ch.Comp.MakeupDB.Get(), ""),
		),

		b.DetailsClass("sect", "data-sect", "reverb").R(
			b.Summary().T("Reverb"),
			toggle(b, "ch", id, "reverb.enabled", "On", ch.Reverb.Enabled.Load()),
			slider(b, "ch", id, "reverb.predelay", "PreDly", 0, 250, 1, ch.Reverb.PreDelayMs.Get(), ""),
			slider(b, "ch", id, "reverb.decay", "Decay", 0, 1, 0.01, ch.Reverb.Decay.Get(), ""),
			slider(b, "ch", id, "reverb.damp", "Damp", 0, 1, 0.01, ch.Reverb.Damp.Get(), ""),
			slider(b, "ch", id, "reverb.mix", "Mix", 0, 1, 0.01, ch.Reverb.Mix.Get(), ""),
		),

		cs.renderModules(b),

		// Bottom of strip: pan, routing, mute, then fader+meter.
		slider(b, "ch", id, "pan", "Pan", -1, 1, 0.01, ch.Pan.Get(), ""),

		b.DivClass("route-row").R(
			b.Label().T("Bus"),
			b.Select("data-role", "group-select", "data-id", strconv.Itoa(id)).R(
				b.Wrap(func() {
					cur := int(ch.GroupIdx.Load())
					opt := func(val int, label string) {
						attrs := []string{"value", strconv.Itoa(val)}
						if val == cur {
							attrs = append(attrs, "selected", "selected")
						}
						b.Option(attrs...).T(label)
					}
					opt(0, "Master")
					for g := 1; g <= cs.GroupCount; g++ {
						opt(g, "Grp "+strconv.Itoa(g))
					}
				}),
			),
		),

		// MUTE and SOLO side by side, as on the desk. SOLO is AFL: the
		// channel goes to the solo bus, which the monitor plays instead of
		// the mix while anything is soloed; the mix itself is unchanged
		// (N-033, mixer.SoloBus).
		b.DivClass("key-row").R(
			b.Wrap(func() {
				attrs := []string{"data-target", "ch", "data-id", strconv.Itoa(id), "data-param", "mute",
					"aria-label", "Mute channel " + strconv.Itoa(id)}
				attrs = append(attrs, pressedAttrs(ch.Mute.Load())...)
				b.ButtonClass("mute-btn", attrs...).T("MUTE")
			}),
			b.Wrap(func() {
				attrs := []string{"data-target", "ch", "data-id", strconv.Itoa(id), "data-param", "solo",
					"aria-label", "Solo channel " + strconv.Itoa(id),
					"title", "Solo: hear this channel alone on the monitor output; the mix and recordings are unchanged"}
				attrs = append(attrs, pressedAttrs(ch.Solo.Load())...)
				b.ButtonClass("solo-btn", attrs...).T("SOLO")
			}),
		),

		faderDeck(b, "ch", strconv.Itoa(id), ch.GainDB.Get(), "ch-"+strconv.Itoa(id)),
	)
	return
}

// renderSource draws the source selector + oscillator/wav sub-controls.
func (cs ChannelStrip) renderSource(b *element.Builder) (x any) {
	ch := cs.Ch
	id := strconv.Itoa(ch.ID)

	srcType := "none"
	oscFreq, oscLevel := 220.0, -18.0
	synthLevel, synthPreset := -12.0, 0
	sfontLevel, sfontPath, sfontProg, sfontDrums, sfontKit := -6.0, "", 0, false, 0
	midiLevel, midiBank, midiPath, midiLoop, midiLen, midiPos := -6.0, "", "", false, 0.0, 0.0
	wavPath := ""
	// Bank reverb/chorus (N-015): on unless the source says otherwise, so a
	// channel switched to sfont/midi shows the default the install uses.
	sfontFX, midiFX := true, true
	switch s := ch.Source().(type) {
	case *source.Oscillator:
		srcType = "osc"
		oscFreq = s.FreqHz.Get()
		oscLevel = s.LevelDB.Get()
	case *source.PolySynth:
		srcType = "synth"
		synthLevel = s.LevelDB.Get()
		synthPreset = s.Preset()
	case *source.SFSynth:
		srcType = "sfont"
		sfontLevel = s.LevelDB.Get()
		sfontPath = s.Path()
		sfontProg = s.Program()
		sfontDrums = s.Drums()
		sfontKit = s.DrumKit()
		sfontFX = s.FX()
	case *source.MidiPlayer:
		srcType = "midi"
		midiLevel = s.LevelDB.Get()
		midiBank = s.BankPath()
		midiPath = s.MidiPath()
		midiLoop = s.Loop()
		midiFX = s.FX()
		midiLen = s.LengthSeconds()
		midiPos = s.PosSeconds()
	case *source.WavSource:
		srcType = "wav"
		wavPath = strings.TrimPrefix(s.Name(), "wav:")
	case *source.LiveSource:
		srcType = "live"
	}

	b.DivClass("src-row").R(
		b.Label().T("Src"),
		b.Select("data-role", "source-select", "data-id", id).R(
			b.Wrap(func() {
				for _, opt := range []string{"none", "osc", "synth", "sfont", "midi", "live", "wav"} {
					attrs := []string{"value", opt}
					if opt == srcType {
						attrs = append(attrs, "selected", "selected")
					}
					if opt == "live" && !cs.Duplex {
						attrs = append(attrs, "disabled", "disabled")
					}
					// No banks on disk means sfont can't be built; disabling
					// (rather than hiding) advertises the feature and hints at
					// the fix — drop an .sf2 into the soundbanks folder.
					if opt == "sfont" && len(cs.Soundbanks) == 0 {
						attrs = append(attrs, "disabled", "disabled")
					}
					// midi playback needs both a bank to render through and a
					// song to play; same disable-to-advertise reasoning.
					if opt == "midi" && (len(cs.Soundbanks) == 0 || len(cs.MidiFiles) == 0) {
						attrs = append(attrs, "disabled", "disabled")
					}
					// wav plays only files from samples/ or recordings/
					// (N-039), so with neither holding a WAV there is nothing
					// to pick. Same disable-to-advertise reasoning. The
					// current source is never disabled, though: a channel
					// still playing a WAV whose file was since removed must
					// not show a greyed-out selection.
					if opt == "wav" && len(cs.WavFiles) == 0 && srcType != "wav" {
						attrs = append(attrs, "disabled", "disabled")
					}
					b.Option(attrs...).T(opt)
				}
			}),
		),
		// Sub-controls; JS shows the row matching the selected type.
		b.DivClass("src-osc", "data-id", id).R(
			slider(b, "src", ch.ID, "osc.freq", "Freq", 20, 5000, 1, oscFreq, "log"),
			slider(b, "src", ch.ID, "osc.level", "Lvl", -60, 0, 1, oscLevel, ""),
		),
		// Additive synth: timbre preset + level. Preset changes are live
		// source-params (like sfont-program), so the select has its own
		// data-role rather than riding the generic slider/toggle path.
		b.DivClass("src-synth", "data-id", id).R(
			b.Select("data-role", "synth-preset", "data-id", id, "title", "Synth preset").R(
				b.Wrap(func() {
					for i, name := range source.SynthPresetNames() {
						attrs := []string{"value", strconv.Itoa(i)}
						if i == synthPreset {
							attrs = append(attrs, "selected", "selected")
						}
						b.Option(attrs...).T(name)
					}
				}),
			),
			slider(b, "src", ch.ID, "synth.level", "Lvl", -60, 0, 1, synthLevel, ""),
		),
		// SoundFont sub-controls: bank + instrument selects and a level trim.
		// Bank changes rebuild the source (new sample set → new synthesizer);
		// program changes are live events into the running synth, so the two
		// selects deliberately carry different data-roles.
		b.DivClass("src-sfont", "data-id", id).R(
			b.Select("data-role", "sfont-bank", "data-id", id, "title", "SoundFont bank").R(
				b.Wrap(func() {
					for _, bank := range cs.Soundbanks {
						attrs := []string{"value", esc(bank)}
						if bank == sfontPath {
							attrs = append(attrs, "selected", "selected")
						}
						b.Option(attrs...).T(esc(sfontBaseName(bank)))
					}
				}),
			),
			// Instruments as the bank names them (N-020; see programOptions),
			// or the GM table before the channel is on a SoundFont.
			b.Select("data-role", "sfont-program", "data-id", id, "title", "Instrument (bank 0 preset)").R(
				b.Wrap(func() {
					for _, o := range programOptions(sfontPath, sfontProg) {
						attrs := []string{"value", strconv.Itoa(o.Prog)}
						if o.Prog == sfontProg {
							attrs = append(attrs, "selected", "selected")
						}
						b.Option(attrs...).T(strconv.Itoa(o.Prog) + " · " + esc(o.Name))
					}
				}),
			),
			slider(b, "src", ch.ID, "sfont.level", "Lvl", -60, 0, 1, sfontLevel, ""),
			// Drums reroutes notes to the GM percussion channel — a live
			// source-param like program, so no rebuild/reload on toggle.
			toggle(b, "src", ch.ID, "sfont.drums", "Drums", sfontDrums),
			// The bank's own reverb+chorus (N-015): on by default because GM
			// banks are voiced for it; off when the strip's reverb should be
			// the only room. Live through the synth's ring, like Drums.
			toggle(b, "src", ch.ID, "sfont.fx", "FX", sfontFX),
			// Kit picks among the bank's channel-9 percussion presets, listed
			// with the bank's own preset names (see drumKitOptions). Live like
			// program — it rides the event ring. Always rendered, even with
			// Drums off: choosing a kit before toggling drums on is a natural
			// flow, and hiding the select would make the feature
			// undiscoverable. A bank switch reloads the page, so the list is
			// rebuilt for the new bank without any client-side refresh.
			b.Select("data-role", "sfont-kit", "data-id", id, "title", "Drum kit (channel 9)").R(
				b.Wrap(func() {
					for _, kit := range drumKitOptions(sfontPath, sfontKit) {
						attrs := []string{"value", strconv.Itoa(kit.Prog)}
						if kit.Prog == sfontKit {
							attrs = append(attrs, "selected", "selected")
						}
						// Names come straight from the bank and already read as
						// kit names ("Orchestra Kit", "Marching Snare"), so no
						// " Kit" suffix is appended.
						b.Option(attrs...).T(strconv.Itoa(kit.Prog) + " · " + esc(kit.Name))
					}
				}),
			),
		),
		// MIDI file player sub-controls: bank + song selects, a transport row,
		// and level/loop. Bank and song changes both rebuild the source (new
		// synthesizer / new parsed file), matching the sfont-bank convention;
		// transport buttons and loop/level are live against the running player.
		b.DivClass("src-midi", "data-id", id).R(
			b.Select("data-role", "midi-bank", "data-id", id, "title", "SoundFont bank").R(
				b.Wrap(func() {
					for _, bank := range cs.Soundbanks {
						attrs := []string{"value", esc(bank)}
						if bank == midiBank {
							attrs = append(attrs, "selected", "selected")
						}
						b.Option(attrs...).T(esc(sfontBaseName(bank)))
					}
				}),
			),
			b.Select("data-role", "midi-file", "data-id", id, "title", "MIDI song").R(
				b.Wrap(func() {
					for _, mf := range cs.MidiFiles {
						attrs := []string{"value", esc(mf)}
						if mf == midiPath {
							attrs = append(attrs, "selected", "selected")
						}
						b.Option(attrs...).T(esc(sfontBaseName(mf)))
					}
				}),
			),
			b.DivClass("midi-transport").R(
				b.Button("data-role", "midi-play", "data-id", id, "title", "Play / resume").T("▶"),
				b.Button("data-role", "midi-pause", "data-id", id, "title", "Pause").T("⏸"),
				b.Button("data-role", "midi-stop", "data-id", id, "title", "Stop").T("⏹"),
				// Position readout driven by the SSE meter stream; the server
				// renders the initial "0:00 / length" so the label is correct
				// even before the first broadcast lands.
				b.SpanClass("midi-pos", "data-id", id).T("0:00 / "+fmtClock(midiLen)),
			),
			// Seek bar (N-017): the song position, moved by the meter stream
			// while playing and by the hand to jump. Not a data-param control:
			// a seek is a transport command, posted once on release (change),
			// not streamed while dragging.
			b.InputClass("midi-seek", "type", "range", "data-role", "midi-seek", "data-id", id,
				"min", "0", "max", strconv.FormatFloat(max(midiLen, 0.001), 'f', 3, 64),
				"step", "any", "value", strconv.FormatFloat(midiPos, 'f', 3, 64),
				"style", fillStyle(midiPos, 0, max(midiLen, 0.001)),
				"aria-label", "Song position, channel "+id,
				"aria-valuetext", fmtClock(midiPos)+" of "+fmtClock(midiLen)).R(),
			slider(b, "src", ch.ID, "midi.level", "Lvl", -60, 0, 1, midiLevel, ""),
			toggle(b, "src", ch.ID, "midi.loop", "Loop", midiLoop),
			toggle(b, "src", ch.ID, "midi.fx", "FX", midiFX), // as sfont.fx
		),
		// WAV picker (N-039): a select over samples/ and recordings/
		// instead of the old free-text path box. The server only loads WAVs
		// from those folders, so offering exactly that list keeps the UI
		// honest, and a change rebuilds the source like the bank/song selects.
		b.DivClass("src-wav", "data-id", id).R(
			b.Select("data-role", "wav-file", "data-id", id, "title", "WAV file (samples or recordings folder)").R(
				b.Wrap(func() {
					for _, o := range wavOptions(cs.WavFiles, wavPath) {
						attrs := []string{"value", esc(o)}
						if o == wavPath {
							attrs = append(attrs, "selected", "selected")
						}
						b.Option(attrs...).T(esc(wavLabel(o)))
					}
				}),
			),
		),
	)
	return
}

// renderModules draws the insert chain with auto-generated param controls
// from each module's ParamSpec metadata, plus the add-module dropdown.
func (cs ChannelStrip) renderModules(b *element.Builder) (x any) {
	ch := cs.Ch
	id := strconv.Itoa(ch.ID)

	b.DetailsClass("sect", "data-sect", "modules", "open", "open").R(
		b.Summary().T("Modules"),
		b.Wrap(func() {
			// data-mid is the insert's stable instance ID (N-043): app.js
			// addresses removes, param changes and pushed updates by it, so
			// a page rendered before another tab edited the chain can't hit
			// the module that moved into this slot. data-idx stays as the
			// position: the server still accepts index from scripts.
			mods, mids := ch.ModulesWithIDs()
			for idx, m := range mods {
				idxStr := strconv.Itoa(idx)
				midStr := strconv.FormatUint(mids[idx], 10)
				// data-fam (N-031) puts the insert in the family its
				// module declares; the stylesheet gives .mod[data-fam]
				// that family's --fam, which the insert's tab, name and
				// sliders all read. No attribute means it inherits the
				// Modules section's blue. FamilyOf only returns names
				// from module.Families(), so the value needs no escaping.
				modAttrs := []string{"data-mid", midStr}
				if fam := module.FamilyOf(m); fam != "" {
					modAttrs = append(modAttrs, "data-fam", string(fam))
				}
				b.DivClass("mod", modAttrs...).R(
					b.DivClass("mod-head").R(
						b.Span().T(esc(m.Name())),
						b.ButtonClass("mod-remove", "data-role", "mod-remove",
							"data-id", id, "data-idx", idxStr, "data-mid", midStr).T("×"),
					),
					b.Wrap(func() {
						for _, spec := range m.Params() {
							scale := ""
							if spec.Scale == module.ScaleLog {
								scale = "log"
							}
							modSlider(b, ch.ID, m.Name(), idx, mids[idx], spec, m.GetParam(spec.ID), scale)
						}
					}),
				)
			}
		}),
		b.DivClass("mod-add").R(
			b.Select("data-role", "mod-select", "data-id", id).R(
				b.Wrap(func() {
					b.Option("value", "").T("+ module…")
					for _, name := range cs.ModuleNames {
						b.Option("value", name).T(name)
					}
				}),
			),
		),
	)
	return
}

// fmtClock renders seconds as m:ss for the midi position/length readout.
// (JS mirrors the same format when updating from the SSE stream.)
func fmtClock(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	s := int(sec)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// modSlider is like slider but addresses a module instance parameter.
func modSlider(b *element.Builder, chID int, modName string, modIdx int, mid uint64, spec module.ParamSpec, value float64, scale string) (x any) {
	attrs := []string{
		"type", "range",
		"data-target", "mod",
		"data-id", strconv.Itoa(chID),
		"data-idx", strconv.Itoa(modIdx),
		"data-mid", strconv.FormatUint(mid, 10),
		"data-param", esc(spec.ID),
		// The module's registry name, so app.js can find a type's params
		// across strips (the crossfader panel reads cross_fader Sides).
		"data-module", esc(modName),
		// N-044: named by channel, module and param; spoken with the
		// module's declared unit (data-unit lets app.js keep it on update).
		"aria-label", esc("Channel " + strconv.Itoa(chID) + " " + modName + " " + spec.Name),
		"aria-valuetext", esc(valueText(value, spec.ID, spec.Unit)),
	}
	if spec.Unit != "" {
		attrs = append(attrs, "data-unit", esc(spec.Unit))
	}
	if scale == "log" {
		attrs = append(attrs, logAttrs(value, spec.Min, spec.Max)...)
	} else {
		// step="any" rather than 1% of the range: a 1% step snapped a
		// default like delay feedback 0.35 to 0.3515, so the first touch
		// changed its readout (N-054). Chrome moves arrow keys by 1% of
		// travel for step="any", the same nudge the old step gave.
		attrs = append(attrs,
			"min", fmtF(spec.Min), "max", fmtF(spec.Max), "step", "any",
			"value", fmtF(value),
			"style", fillStyle(value, spec.Min, spec.Max),
		)
	}
	b.DivClass("ctl").R(
		b.Label().T(esc(spec.Name)),
		b.Input(attrs...).R(),
		b.SpanClass("readout").T(readoutText(value, spec.ID)),
	)
	return
}

// wavOptions is the WAV select's option list: the scanned files, plus the
// channel's current WAV when it is no longer on disk (deleted or renamed
// after it was loaded; the decoded audio is still in memory and playing).
// Without that extra entry the select would show some other file as
// selected while this one plays.
func wavOptions(files []string, current string) []string {
	if current == "" {
		return files
	}
	for _, f := range files {
		if f == current {
			return files
		}
	}
	return append([]string{current}, files...)
}

// wavLabel names a WAV by its folder and file ("samples/kick.wav",
// "recordings/bounce-20260729-140901.wav"). Unlike banks and songs, WAVs
// come from two folders, so the folder is part of the name. Only the last
// folder segment is used, so an absolute samplesDir in config.json doesn't
// fill the select with a long path.
func wavLabel(path string) string {
	return filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path)
}
