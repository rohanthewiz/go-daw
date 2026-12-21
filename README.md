# go-daw

A web-controlled digital audio workstation / mixing console in Go for macOS.

```
┌─────────┐ HTTP/SSE/WS  ┌─────────┐  atomics  ┌──────────────┐
│ browser │◄────────────►│  web    │◄─────────►│ audio engine │──► speakers
│ mixer UI│              │ (rweb)  │           │ (miniaudio)  │◄── mic/interface
└─────────┘              └────┬────┘           └──────┬───────┘
                              │ scenes JSON           │ master tap
                         ┌────▼────┐             ┌────▼─────┐
                         │  bytdb  │             │ recorder │──► WAV
                         └─────────┘             └──────────┘
```

## Features

- **Configurable channel count** (`config.json` or `-channels N`), plus group buses and a master bus with an always-on safety limiter.
- **Per-channel strip**: input gain, constant-power L/R pan, noise gate (hysteresis + attack/hold/release), high-pass and low-pass filters, 3 parametric EQ bands (RBJ biquads), compressor/limiter (soft knee, ratio ≥ 20 acts as a limiter), reverb with configurable pre-delay (Schroeder/Freeverb topology), mute, and **solo** (AFL: the speakers play only the soloed channels from a solo bus with its own safety limiter, while the mix, meters and recordings carry on unchanged; a lit SOLO key in the top bar clears them all).
- **Sources per channel** (the strip's **Src** select): live capture (full duplex), WAV file playback (`samples/*.wav` or a bounce from `recordings/`; 16/24-bit PCM + float, auto-resampled), a test oscillator, the additive synth (eight presets, see below), a SoundFont instrument (any `soundbanks/*.sf2` bank: 128 GM programs, plus drum mode with the bank's own kits), or a MIDI song player (`midifiles/*.mid`, or a lesson take's `.mid` from `recordings/`, rendered through a bank, with play/pause/stop, a seek bar that chases program and controller state to the new spot, and a loop switch that applies to the song already playing). Both bank sources have an **FX** key for the bank's own reverb and chorus, on by default, off when the strip's reverb should be the only room.
- **Audio module plugins**: builtin registry (tremolo, delay) plus external Go plugins loaded from `plugins/*.so`. Parameter UIs are auto-generated from module metadata.
- **Grouping**: route any channel to a group bus (group gain/mute) or direct to master.
- **Digital memory**: named scenes snapshot the entire console to bytdb (pure-Go embedded DB); recall live without stopping audio. Plus master-bus recording to `recordings/*.wav`.
- **Virtual piano**: 25-key on-screen keyboard driving a polyphonic additive synth (eight timbre presets: piano, e.piano, organ, pad, pluck, bell, flute, reed) on any channel — playable by mouse/touch (strike position = velocity), computer keyboard (tracker layout, Z/X octave), or a hardware MIDI keyboard via Web MIDI (device picker, hot-plug, stuck-note panic on unplug; its program buttons pick the instrument, drum kit or synth preset of the piano's channel).
- **Piano tutorial**: built-in guided lessons served from `/api/lessons` — scales, first melodies (Mary Had a Little Lamb, Twinkle Twinkle, Ode to Joy), and chord progressions. Target keys get amber guide rings, wrong notes flash red and are counted, chord steps require the full set held at once, and **Listen** plays the lesson through the synth. Any input route (mouse, keys, MIDI) can answer. With **Rec** lit, Start records each pass from the moment the lesson arms until just after its last step: a WAV of the mix (the REC recorder, which lights while it runs) and a `.mid` of the notes and pedal, in the tempo and meter of the count-in, side by side in `recordings/` as `lesson-<lesson>-<time>`. Load the `.mid` on a MIDI song player to hear the pass back on any instrument, or open it in a DAW. A pass where nothing was played is deleted, not kept.
- **Getting-started tour**: a 35-step guided walk over the live console, served
  from `/api/tour` and launched by **◈ Tour** in the transport bar (it opens
  itself on a first run). Each step spotlights a real control by CSS selector,
  auto-opens the collapsed section it lives in, and dims everything else —
  without blocking the page, so "try it now" tips are actually doable. The step
  index rides `sessionStorage`, so changing a source mid-tour reloads the page
  and picks up exactly where you were, and steps whose target is missing or
  hidden are skipped. The server drops steps this instance can't demonstrate
  (live input on a playback-only run, SoundFonts with no banks on disk).
  Fifteen of the steps carry a **verifiable ask** — "Start the click", "Add a
  module to the chain", "Play a note" — shown as a checkbox that ticks itself
  the moment you actually do it. Detection watches the state the mixer already
  renders rather than a particular widget, so a note played on the computer
  keyboard or a hardware MIDI keyboard counts exactly as much as a clicked one;
  the three asks whose action reloads the page (source, module, scene) compare
  against a snapshot taken when the step opened, so they survive it. Ticking an
  ask never advances the tour — it lights up **Next** and leaves the pace to you.
  Finishing or dismissing the tour records the catalog version you saw; when a
  later version adds steps (tagged `Since` in `tour/steps.go`), it opens itself
  once on just those, with their sections marked **new** in the section picker.
- **Web UI**: rweb server, element-rendered HTML, go-styl (Stylus) styling,
  SSE-driven meters (~12 Hz), tiny vanilla-JS client. The surface is styled
  after the Soundcraft Ui24R: near-black chassis, colour-coded processing
  sections (EQ red, dynamics green, effects blue, input orange), recessed
  slots with silver caps, lamp-style on/off keys, cyan LED value windows, and
  segmented green/amber/red meters on a grey bezel. Every strip runs the full
  height of the console so the fader decks line up on one row, and readouts
  are unit-aware (`L45`, `1.2k`, `4.0:1`, `-6.5`). Open tabs stay in step:
  a control moved in one moves in every other (linked cross_fader positions
  included), keys played in one light in the others, and a tab that missed
  changes or whose layout changed elsewhere says so.

## Build & run

Requires Go ≥ 1.26 (module toolchain auto-switches) and Xcode Command Line Tools
(clang, for the miniaudio cgo bindings — the only cgo dependency).

```bash
go build -o godaw .
./godaw                      # open http://localhost:8000
./godaw -channels 12         # more channels
./godaw -no-input            # playback-only (skip mic capture)
./godaw -addr :8000          # open the UI to the LAN (tablet as control surface)
./godaw -addr 127.0.0.1:9000 -sr 44100 -block 512
```

Defaults live in `config.json`; flags override the file.

### Network exposure

The console has no login, so by default it listens on `127.0.0.1:8000` and
only this computer can reach it. To use a tablet or a second machine as a
control surface, start with `-addr :8000` (or set `"httpAddr": ":8000"` in
`config.json`). Every device on the network can then drive the console, and
startup logs a warning saying so. While bound to loopback, requests whose
`Host` header isn't `localhost` or a loopback IP are refused, which stops a
web page from reaching the console through DNS rebinding.

Piano notes and the sustain pedal travel over one WebSocket per tab
(`/ws/play`) rather than a POST per key, which matters most for a tablet on
Wi-Fi: each key is one small frame, in order. If a device drops off the
network with keys down, the server releases them within about ten seconds
instead of leaving them ringing. While the socket reconnects, notes go by
POST as before. The socket refuses cross-origin pages, like POSTs.

In either mode, file-backed sources load only from their folders: WAVs from
`samples/` and `recordings/`, SoundFont banks from `soundbanks/`, MIDI songs
from `midifiles/` and `recordings/` (`samplesDir`, `recordingsDir`, `soundbanksDir`, `midiDir`
in `config.json`). The UI offers those folders' files in its selectors; a
request or a recalled scene naming a file elsewhere is refused, and the
channel stays silent with a warning.

### Microphone permission

The first duplex run makes macOS prompt for microphone access for your
terminal app. If it's denied, capture is silent — re-enable it under
**System Settings → Privacy & Security → Microphone**, or run with
`-no-input`. If duplex init fails for any reason the engine automatically
falls back to playback-only (the UI shows a `playback-only` badge).

Monitor live input on headphones — speakers will feed back into the mic.

## Writing an audio module plugin

A plugin is a `package main` that exports one symbol:

```go
func NewModule() module.AudioModule
```

That's the entire contract. Everything else — the UI dropdown entry,
auto-generated parameter sliders, chain insertion, and scene persistence —
comes for free from the `AudioModule` interface. There is no registration
code to write: the loader globs `plugins/*.so` at startup, looks up
`NewModule`, and registers the factory under the module's `Name()`.

### Walkthrough: the Bass Xpander (`plugins/src/bass_xpander/`)

A bass enhancer that adds tanh-generated harmonics and a flip-flop
sub-octave under a crossover frequency. It shows every part of the
contract in one file.

**1. Create the source under this repo** at `plugins/src/<name>/main.go`.
It must be `package main` (with an empty `func main()` so `go build ./...`
still passes) and live in this module — see the toolchain gotcha below.

**2. Hold parameters in atomic cells.** `Process` runs on the audio thread
while the web UI writes params from HTTP handlers, so back every parameter
with a `dsp.ParamCell` (a lock-free atomic float):

```go
type BassXpander struct {
	xover  *dsp.ParamCell // crossover Hz
	drive  *dsp.ParamCell // waveshaper gain
	amount *dsp.ParamCell // harmonics level
	sub    *dsp.ParamCell // sub-octave level
	// ... fixed-size DSP state (filter memories, envelope, flip-flop)
}

func NewModule() module.AudioModule {
	return &BassXpander{
		xover:  dsp.NewParam(150),
		drive:  dsp.NewParam(4),
		amount: dsp.NewParam(0.5),
		sub:    dsp.NewParam(0.4),
	}
}
```

**3. Implement the five interface methods:**

- `Name() string` — registry key and UI label (`"bass_xpander"`).
- `Init(sampleRate float64, maxBlock int) error` — called once on the
  control plane; do **all** allocation here, sized for `maxBlock`.
- `Process(l, r []float32)` — transform the block in place. Realtime
  rules: no allocation, locks, logging, or blocking. Read each ParamCell
  once per block, not per sample.
- `Params() []module.ParamSpec` — metadata the web UI turns into sliders
  (min/max/default/unit, `ScaleLog` for frequency-like knobs):

```go
func (b *BassXpander) Params() []module.ParamSpec {
	return []module.ParamSpec{
		{ID: "xover", Name: "Crossover", Unit: "Hz", Min: 50, Max: 400, Default: 150, Scale: module.ScaleLog},
		{ID: "drive", Name: "Drive", Min: 1, Max: 10, Default: 4},
		{ID: "amount", Name: "Harmonics", Min: 0, Max: 1, Default: 0.5},
		{ID: "sub", Name: "Sub Level", Min: 0, Max: 1, Default: 0.4},
	}
}
```

- `SetParam(id, value)` / `GetParam(id)` — switch on the param ID and
  forward to the matching ParamCell.

**Optional: declare a family.** Every insert is drawn in the Modules
section's blue, the effects family. A module that does another job can also
implement `module.FamilyMember` to take that family's colour: its header tab,
name and slider fills then match the strip section it behaves like:

```go
func (c *Comp) Family() module.Family { return module.FamilyDynamics }
```

The families are `FamilyEffects` (blue, the default), `FamilyDynamics`
(green, like Gate/Comp), `FamilyEQ` (red, like Filters/EQ), `FamilyInput`
(orange, like the source row) and `FamilyPan` (teal, like Pan). A module
names a family, not a colour, so the console stays inside its palette. An
unknown name falls back to blue and is logged once when the plugin loads. The
Bass Xpander doesn't declare one, so it stays blue.

**4. Build the `.so`** (from the repo root, same toolchain as the binary):

```bash
go build -buildmode=plugin -o plugins/bass_xpander.so ./plugins/src/bass_xpander
```

**5. Restart `godaw`.** The startup log shows
`Loaded plugin module name=bass_xpander`, and the module appears in every
channel's module dropdown with its four sliders. To verify outside the
app, `go run ./arch_test_scripts/plugin_smoke` loads all plugins and runs
a block through each.

**Go plugin gotchas (read before debugging a load failure):**

- The `.so` must be built with the **exact same Go toolchain version and the
  identical versions of every shared dependency** as the `godaw` binary —
  including `go-daw/module` itself. The practical rule: keep plugin sources
  in this repo under `plugins/src/<name>/` so they build from the same
  `go.mod`, and rebuild every `.so` after any `go.mod` change.
- A mismatch shows up as `plugin was built with a different version of
  package …` at startup; the plugin is skipped (never fatal) and the app
  continues with builtin modules.
- Plugins can't be unloaded; removing a module from a channel only drops the
  instance.
- `Process(l, r []float32)` runs on the realtime audio thread: no
  allocation, locks, logging, or blocking. Exchange parameters through
  atomics (see `dsp.ParamCell`).
- The host clamps every `SetParam` value to your `ParamSpec` Min/Max and
  rejects unknown IDs (`mixer.SetModuleParam`), so declare honest ranges:
  they are enforced, not just slider hints.
- A panic inside `Process` is contained: the block is silenced, the module
  is bypassed until it is removed or the chain is replaced, and the strip
  shows a red fault rail. It no longer takes the process down, but it is
  still a bug.
- Plugins share the `dsp` and `module` packages with the host, so *any*
  change to those packages (not only go.mod) requires rebuilding every `.so`.

## Architecture notes

- **Realtime contract**: the miniaudio callback never allocates, locks, or
  logs. All control-plane ↔ audio-thread exchange is via atomic parameter
  cells and copy-on-write pointers (source swaps, module chains, biquad
  coefficient sets), so an HTTP request can never priority-invert the
  CoreAudio thread.
- **Signal flow**: source → gain → gate → HPF → LPF → EQ×3 → comp →
  modules → reverb → pan → (group | master) → limiter → output, with
  per-block linear ramps on gain/pan to prevent zipper noise.
- **Fault containment**: each strip scans its output for NaN/±Inf once per
  block. A bad sample (corrupt float WAV, misbehaving plugin) silences that
  strip for the block and resets its filters, dynamics and reverb, instead
  of latching into recursive DSP state and, via the master limiter,
  silencing the whole console. The master bus has the same guard. Faults
  are counted, logged once per episode, and shown as a red strip rail.
- **Recording** taps the master bus into a lock-free SPSC ring; a drain
  goroutine owns all disk I/O. The WAV header is checkpointed about once a
  second, so a crash leaves a playable file missing at most the last
  second. Takes never overwrite each other (exclusive create, `-2` suffix
  on a same-second collision). Blocks the disk couldn't keep up with are
  written as silence where they fell, so the rest of the take keeps its
  timing; they and any write errors are reported in the UI, and a take
  stops cleanly at the 4 GiB WAV limit.
- **Input validation at the edges**: strip, source and module parameters
  are clamped server-side (live API and scene recall alike), WAV headers
  are validated before decoding, a recover middleware turns a handler
  panic into a 500, and cross-origin POSTs are refused. Source files load
  only from the configured folders, and the default bind is loopback (see
  [Network exposure](#network-exposure)).
- **Scenes** are single JSON documents in one bytdb table (no FKs); save is
  an upsert, recall applies through the same atomic cells the UI uses.

## Layout

```
audio/        engine (malgo device + block dispatch), sources (osc/wav/live)
dsp/          biquad EQ/filters, gate, compressor, reverb, pan, ParamCell
mixer/        Channel/Group/Master strips, console, scene state
module/       AudioModule interface, registry, .so loader, builtins
record/       SPSC ring, WAV writer, recorder lifecycle, lesson-take MIDI capture + SMF writer
store/        bytdb scene persistence
tour/         built-in getting-started tour (pure data, served as JSON)
tutorial/     built-in piano lesson catalog (pure data, served as JSON)
web/          rweb server, handlers, SSE meters, play socket, element UI, styl styles
plugins/src/  example external plugins (flanger, bass_xpander, cross_fader)
```

## Tests

```bash
go test ./...        # DSP sanity (EQ gain, compressor, gate, reverb), polysynth,
                     # scene round-trip, tutorial and tour catalog invariants,
                     # console readout formats (server/client must agree),
                     # fault containment, mute ramps, scene clamping, module
                     # panic bypass, malformed WAVs, recorder crash safety
go test -race ./mixer ./record   # the lock-free paths (module chain CAS, ring)
```

Smoke-test programs (engine tone, plugin load, recording) are archived in
`arch_test_scripts/`; run any with `go run ./arch_test_scripts/<name>`.
`styl_check` compiles `web/styles/main.styl` and reports errors (or prints the
CSS with `-print`) without booting the audio engine:

```bash
go run ./arch_test_scripts/styl_check
```

`ui_shot/shot.sh` screenshots or scripts the real console UI in headless
Chrome without opening an audio device: it builds `ui_server` (the web UI
over a console whose engine is never started, so no sound and no mic prompt)
against a scratch database, then drives Chrome over the DevTools protocol.
Needs Node ≥ 22 and Google Chrome:

```bash
arch_test_scripts/ui_shot/shot.sh /tmp/console.png --full
arch_test_scripts/ui_shot/shot.sh --no-shot --eval 'document.querySelectorAll(".strip").length'
```
