# Session: DSP rate scaling and denormals, slider overflow, accessibility, exact slider positions (N-045, N-052, N-044, N-054)

- **Session ID**: `17ab68de-4ae1-449a-81c6-8465fc6c52d4`
- **Date**: 2026-12-01 11:52
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1141-n047-n048-n041-level-bankcache-recorder-gaps.md`

## What was asked

Fifth batch of the `/work-next-list` run:

- **N-045**: DSP assumes 48 kHz and a fast float CPU. This covers the gate
  coefficients, the recorder ring size, and denormals.
- **N-052**: source-row sliders overflow the strip. The harness found this
  on its first shot.
- **N-044**: accessibility gaps.
- **N-054**: raised during N-044. Log sliders' readouts jump on first touch.

## What was built

### N-045 (`39e15fe`)

- **Gate detector rate:** `dsp/gate.go` computes `envAtk/envRel = c^(48000/fs)`
  from the tuned 48 kHz constants (`envAtk48k`, `envRel48k`) in `NewGate`.
  The time constants (~0.2 ms and ~30 ms) are now the same at any rate. At
  48 kHz the exponent is 1, so output is bit-identical. The old comment's
  "~0.5 ms attack" was wrong and is corrected.
- **Ring size:** `record.Start` sizes the ring from `ringSlackSeconds` (2.5
  s). The old fixed 1<<18 samples was 2.7 s at 48 kHz but 0.7 s at
  192 kHz. At 44.1 and 48 kHz it is still exactly 1<<18. The comments that
  said "1.3 s" are fixed.
- **Denormal flushing:** new `dsp.FlushDenormal` / `FlushDenormal32`
  (`denormalFloor` 1e-15, about -300 dB), applied to:
  - the reverb comb `lp` and buffer writes, and the allpass buffer writes
  - the biquad `z1`/`z2`, once per block
  - the gate and compressor release envelopes
  - the builtin delay's feedback line
- **Plugins:** rebuilt, because they import `dsp` (toolchain identity).
  Their internals were not touched.

### N-052 (`e543274`)

- `.src-osc`, `.src-synth` and the other source rows got `min-width 0`.
  They are flex items of `.src-row`. Their automatic min-width is their
  min-content width, and a range input's intrinsic ~129 px counts toward
  that even with its own `min-width 0`. So the rows sat at 215 px in a
  158 px row.

### N-044 (`8ec6da3`)

- **Server** (`web/ui/controls.go`):
  - `ariaName(target, id, param, label)` builds names like "Channel 3 EQ
    mid frequency", "Channel 1 gate" (toggles are named by section) and
    "Channel 1 source oscillator level". It uses the `ariaSections` and
    `ariaWords` maps.
  - `valueText(v, param, unit)` returns the readout plus a unit, with pan
    spelled out. A module's declared unit wins.
- **Where it applies:**
  - `slider()` and `toggle()` get `aria-label`; `slider()` also gets
    `aria-valuetext`.
  - Faders get `faderName` and `aria-valuetext`.
  - Module sliders are named "Channel N <module> <param>" and carry
    `data-unit`.
- **Pressed state:** MUTE (channel and group), REC and CLICK carry
  `aria-pressed` via `pressedAttrs`.
- **Client** (`app.js`):
  - `fmtValueText` mirrors `valueText`, and `updateReadout` sets
    `aria-valuetext`.
  - `setPressed(el, on)` sets both `data-on` and `aria-pressed`. It is used
    for mute (click, rollback, push), REC (start, stop, meters) and the
    metronome.
  - `spaceActivates(t)` leaves Space to a focused button, checkbox, radio,
    summary or `role=button`.

### N-054 (`e2babe7`)

- `logPos` returns a float. `logAttrs` renders the position to three
  decimals with `step="any"`, used by both strip and module log sliders.
- Module linear sliders use `step="any"` instead of a 1% step.
- The freq readout switches to kHz when `round(v) >= 1000`, in both Go
  and JS.
- `shot.mjs` got `--key` (real CDP key events to the focused element)
  and `--after` (scripts run after the keys).

## Design decisions

- **Gate rate scaling is the exact exponent, not new time-constant
  constants.** `c^(48000/fs)` preserves the tuned behavior bit-for-bit at
  48 kHz, so nothing changes for the default config.
- **Flush where state is stored, not FTZ/DAZ.** Go has no portable way to
  set the CPU's flush-to-zero mode.
  - The biquad is flushed per block because its state is float64. Falling
    from 1e-15 to the subnormal range takes even a fast pole (r = 0.5) about
    1000 samples, so a block can't get there between flushes.
  - The reverb is flushed per sample because its buffers are float32 and
    recirculate.
- **Accessible names spell out the legends.** "frequency", not "Frq", which
  is clearer for screen readers. This departs from strict "label in name".
  The visible legends are abbreviations, and names like "Channel 3 EQ mid
  frequency" still start where a voice user would look.
- **Space goes to the focused control.** A focused MUTE now presses with
  Space, as it does everywhere else on the web. The pedal still works from
  the keys, sliders and the page. Sliders take arrows, not Space, so they
  keep the pedal.
- **`step="any"` instead of a finer integer grid.** At 0..10000 with step 1,
  arrow keys would move 0.01% per press. With `step="any"`, Chrome moves 1%
  of travel per press, measured below. That is a better keyboard nudge than
  the old 0.1%, and the rendered position stays exact.

## Verification

- `TestGateDetectorFollowsSampleRate`: the release tau is equal at 44.1,
  96 and 192 kHz, and the coefficients are exactly the constants at 48 kHz.
- `TestRecursiveStateFlushesToZero`: after a 0.2 s tone and 10 s of
  silence, every biquad, compressor, gate, comb and allpass state is
  exactly 0. Without the comb flush, about 2e-31 remains.
- `TestRingSizedByTime`.
- `TestAccessibleNames` and `TestValueText`. `TestReadoutText` gained the
  999.997 and 999.4 cases.
- Headless Chrome (`ui_shot`):
  - **N-052:** no control in any strip ends past its strip edge, and the
    osc and synth readouts (hidden off the edge before) now show.
  - **Names and values:** all 272 sliders are named and carry value text.
    After a no-op input, the JS value text equals the server's on all 272.
    Before N-054 there were 41 mismatches, all from quantized positions.
  - **Keys:** `aria-pressed` follows MUTE. A synthetic Space is left
    unprevented on MUTE and a toggle, and pedals from a slider. A real
    Space on a focused MUTE toggles it with no pedal POST. Two real
    ArrowRight presses move EQ mid by 20 positions.
- `go test -race ./record` passes and `go test ./...` is green.
  `plugin_smoke` is OK after the rebuild.

## Notes

- Channels 4-8 sit in the horizontally scrolling `.channels` bank at
  1440 px. That is by design, not a defect.
- `gofmt -l` still flags `web/ui/page.go` and `web/ui/transport.go`. That
  drift was already there.

## Next

Closed: N-045, N-052, N-044, N-054. Declined: None. Raised: N-054. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
