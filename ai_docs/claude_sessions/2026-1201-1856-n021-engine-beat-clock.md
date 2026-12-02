# Session: Engine-side metronome beat clock (N-021)

- **Session ID**: `19280b74-a2e3-4124-b6d4-2d4e5a728b3c`
- **Date**: 2026-12-01 18:56
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1835-n039-network-exposure.md`

## What was asked

Next-list item **N-021**: "If sample-accurate click spacing ever matters,
move the beat clock into the engine (samples-per-beat counter in the
callback); the browser only starts/stops it." Before, `app.js` ran a
drift-corrected `setTimeout` chain and POSTed `/api/click` once per beat, so
each click landed at the next block boundary after an HTTP round trip:
jitter from timers, the network and the OS, and one metronome per tab.

## Architecture

```
browser (any tab)                         Go engine
┌──────────────────────────┐  POST        ┌──────────────────────────────────┐
│ CLICK {on}               │ /api/        │ metroClock (atomics in)          │
│ BPM   {bpm}              │ metronome ─► │  on, bpmBits, perBar, phaseReq   │
│ meter {beats}            │ (partial)    │ audio thread: toNext -= n,       │
│ tap   {bpm, rephase}     │              │  click starts at ceil(toNext)    │
└──────────▲───────────────┘              │ pub: beat<<32|barPos<<24|toNext  │
           │  "ctl" t:"metro" push        └───────────────┬──────────────────┘
           │  meter frame metro:{beat,pos,per,next ms} ◄──┘ (read under pushMu)
```

## Changes by layer

### `audio/metronome.go` (new)

- `metroClock`. Cross-thread fields are atomics only: `on`, `bpmBits`,
  `perBar`, `phaseReq` (control plane writes) and `pub` (audio thread
  writes). Audio-thread-owned: `running`, `beat`, `toNext` (samples from the
  block start to the next beat, fractional), `spb`.
- `Set(MetroState)` clamps BPM to `MetroMinBPM..MetroMaxBPM` (30–300, NaN to
  30) and beats < 1 to 4. On an off→on transition it zeroes `pub` before
  raising `on`, so readers see "not started" (Beat 0), not the last run.
- `sync()` (once per block): off→on starts a fresh run (beat 0, toNext 0,
  so the accent sounds on the block's first frame). A tempo change scales
  `toNext` by `newSpb/oldSpb`, which keeps the fraction of the beat still to
  go. A changed `phaseReq` sets `toNext = spb`. `spb` is floored at 1 so a
  nonsense sample rate can't hang the beat loop.
- `pub` packs beat count (32 bits), the next beat's bar position (8 bits)
  and samples to the next beat (24 bits) into one word. A reader never sees
  a torn pair.

### `audio/click.go`

- `clickGen` embeds `metro metroClock`. `Render` was split into
  `startBurst(accent)` and `mix(out, from, to)`. The beat loop splits the
  block at each beat: `at = ceil(toNext)`, mix up to it, start the burst,
  `toNext += spb`; then `toNext -= n` and publish. `at == n` is legal (the
  burst starts on frame 0 of the next block). One-off `Trigger` (count-ins)
  still starts at frame 0.

### `audio/engine.go`

- `SetMetronome`, `RephaseMetronome`, `Metronome()`, `MetronomePos()` and
  `SampleRate()`. Comments for `TriggerClick` and the processBlock step 8
  updated.

### `web/handlers.go`, `web/server.go`

- `POST /api/metronome`: `metronomeReq` with pointer fields (`on`, `bpm`,
  `beats`) plus `rephase`. It rejects a non-finite BPM, checks beats against
  the `metro.beats` settings whitelist and clamps BPM. Under `srv.metroMu`
  it reads before, applies the change and pushes `metroChanges(before,
  after)` (only what changed) as `ctlChange{T:"metro", Param:"on"|"bpm"|"beats"}`.
- `initMetronome()` runs at `Start` and loads `metro.bpm` and `metro.beats`
  into the engine, which starts off. Bad saved values fall back to 120 and 4.
- The page renders the metronome from the engine (`MetroOn`, `fmtBPM`,
  beats), not from the settings.
- Meter frames carry `metro` (package-level `metroInfo`, built by
  `srv.metroFrame()` under `pushMu`) while the metronome runs: `{beat, pos,
  per, next}`, with `next = -1` while `beat == 0`. The field is omitted
  while it is off.

### `web/ui/transport.go`, `page.go`

- `MetroOn` renders CLICK with `pressedAttrs`. Comments updated. Both files
  were gofmt'd: only the pre-existing field-alignment drift in the blocks
  touched here.

### `web/assets/app.js`

- The browser beat clock is gone (`metroTick`, `metroTimer`, `metroNext`,
  `metroBeat`). `metroOn` starts from the rendered key.
- `sendMetro(change)` posts partial bodies and `markSent`s only the keys
  sent. `metroSet(on)` is optimistic with rollback and sets
  `metroHoldUntil` (500 ms).
- BPM: `input` sends only in-range values after 150 ms. `change` clamps,
  writes the clamped value back and sends. Meter `change` sends `{beats}`.
  A tap sends `{bpm, rephase:true}`, which the engine ignores while off.
- `metroFrame(d.metro)` is called from `onMeters`. It heals `metroOn` from
  frame presence (outside the hold window), flashes at once for a beat no
  timer covered, and re-aims one `setTimeout` at `next` for the next beat.
- `applyMetroCtl` handles `t:"metro"` pushes. The BPM input is skipped while
  it has focus.
- The persistence (`saveMetroBpm`, meter setting) is unchanged. Comments
  updated.

### Other

- `tour/steps.go`: the metronome step says the engine keeps the clock.
- `arch_test_scripts/ui_server/main.go`: in the harness, CLICK lights but
  never flashes, because no callback runs.

## Design decisions

- **Ceil + fractional carry.** Each beat sounds on the first frame at or
  after its true time, error under one sample, and the error never
  accumulates.
- **Phase-preserving tempo change**, like a DAW, instead of the old
  "applies next beat" (up to 2 s late at 30 bpm).
- **Partial updates, not full state.** The first version posted the whole
  state. The two-tab headless check showed both failure modes: a BPM commit
  and a meter pick posted together landed out of order and the meter change
  was lost, and a hidden tab that missed another tab's "off" switched the
  metronome back on with its next tempo edit. Pointer fields plus `metroMu`
  fixed both.
- **Flash from predicted beat times.** Frames every 80 ms would make an
  on-arrival flash up to 80 ms late, so each frame re-aims a timer at
  `next`. A beat count that jumped is caught up at once. `beat == 0` /
  `next == -1` keeps the UI harness (no callback) from flickering.
- **Metro state read under `pushMu`**, so a frame can't contradict an "on"
  push queued before it.
- **Count-ins stay browser-paced** on `/api/click`: their timers also drive
  the countdown text and the record/arm step.
- **One console-wide metronome.** It survives reloads and runs with no tab
  open, like MIDI playback. This was accepted rather than auto-stopping it.

## Verification

- `audio/metronome_test.go`: onsets are read from the rendered audio (a
  burst starts at phase zero, after a run of zeros).
  `TestMetronomeSpacingIsSampleExact` covers 120/48k/256, 127/48k/512
  (fractional), 97/44.1k/300 and 300/48k/4096, checking `ceil(k*spb)` for 40
  beats plus the accent pattern. Mutation-checked: Floor instead of Ceil,
  and dropping the fractional carry, both fail it. Also tempo change keeps
  phase, rephase keeps the bar, stop/restart (accent at once, `pub` reset),
  `Pos`, input clamps, a one-off click doesn't start the clock, and a
  concurrent control/render race test.
- `web/metronome_test.go`: `TestMetroChanges` and `TestInitMetronome`
  (defaults, saved, corrupt, out of range). `web/ui/transport_test.go`:
  `TestMetroKeyRendersEngineState`.
- `go vet` clean; `go test -race ./...` all pass.
- Headless Chrome (`ui_shot/shot.sh`, ui_server):
  - Two tabs: A's on/BPM/meter reached B; concurrent BPM+meter both stuck;
    a reload rendered on, 90 bpm and 3/4.
  - A hidden tab's stale tempo edit left the metronome off.
  - Typing 1 → 11 → 110 posted only 110.
  - The API refused beats 5 and a non-numeric BPM with 400 and clamped 1e9.
- `--fake-sse` frames: the key healed on and off, the hold survived a stale
  frame, and flashes fired at 0 (accent), 203, 363 (catch-up) and 424
  (accent) ms against targets of 0/200/360/420.
- Screenshot: CLICK lit with 96 bpm and 3/4 after a reload.
- In headless Chrome, `window.open` hides the opener, whose SSE stream then
  closes by design. Pushes can only be observed in the newest tab.
- Not done: running the real app with sound (N-056).

## Next

Closed: N-021. Declined: None. Raised: N-056, N-057. Deferred: None.
Promoted: None. Moved: None. Updated: N-049.
Full list: `ai_docs/todo/next-list.md`.
