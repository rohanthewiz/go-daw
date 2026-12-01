# Session: Clip LEDs, top-bar master meter and clock, tour section jump (N-029, N-030, N-028)

- **Session ID**: `17ab68de-4ae1-449a-81c6-8465fc6c52d4`
- **Date**: 2026-12-01 11:58
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1152-n045-n052-n044-n054-dsp-rate-denormals-a11y-sliders.md`

## What was asked

This is the sixth batch of the `/work-next-list` run. It covers three UI items
left over from the Ui24R restyle and the tour sessions:

- **N-029**: a latching clip indicator on the meters
- **N-030**: a master meter and a clock in the top bar
- **N-028**: a skip-to-section control in the tour balloon

## What was built

### N-029 and N-030 (`2671766`)

**Server**

- `mixer/meter.go`:
  - `Meter` gained a `clips atomic.Uint64`. It counts blocks whose own
    peak reached `clipLevel` (1.0, full scale), checked before the decay
    merge.
  - `blockLevels` now returns `over`, and there is a new `Clips()`.
- `web/server.go`: meter frames carry `clips` and `grpClips` (arrays
  aligned with `ch`/`grp`) plus `masterClips`. All three are omitted while
  nothing has clipped, via `clipCounts`.

**Markup**

- `web/ui/fader.go`: `meterHTML` adds a `.clip-led` button as the meter's
  top segment. Its `aria-label` is "Clear clip indicator, channel 3"
  (`meterName`).
- `web/ui/transport.go`: the transport bar adds `.top-meter` (L/R
  `.tm-row`s with rms fill and peak tick, plus a `.tm-clip` lamp,
  `aria-hidden`) and `<time id="top-clock">`.

**Client** (`web/assets/app.js`)

- `latchClips` / `setClip`:
  - The first frame is the baseline. Any later growth latches.
  - A count that went down means the server restarted, so any nonzero
    count then counts as new.
  - Clicking the LED, the meter or the top meter clears the latch. The
    master latch also drives the top meter's lamp.
- `paintTopMeter`: L and R are painted from the master entry of the same
  frame, using `paintMeter`'s quantize-and-skip rule.
- `tickClock`: shows HH:MM and re-arms on each minute boundary.

**Styles** (`main.styl`): the LED is dark red, lit as `#e83b45` with a glow.
The top meter uses the strip meters' gradient, and the clock is an LED
window.

**Harness** (`arch_test_scripts/ui_shot/shot.mjs`):

- `--preload` adds a script that runs before the page's own scripts
  (`addScriptToEvaluateOnNewDocument`).
- `--fake-sse` replaces `EventSource` with a stand-in that never connects,
  so a check can call `window.__sse(msg)`. This is how meter frames can be
  checked even though the UI-only server can't produce them.

### N-028 (`1ffba76`)

- `web/ui/tour.go`: `#tour-section` is now a `<select>`.
- `main.styl`: it is styled as the gold label (no chrome, gold caret,
  `field-sizing: content`).
- `app.js`: `fillSections()` builds the options once the steps load.
  `paintStep` selects the current section. On change, the tour goes to
  that section's first step, searching forward.

## Design decisions

- **The clip latch comes from a count, not a flag or the peak.**
  - The decaying peak has fallen about 10 dB by the next frame.
  - A server-side sticky flag would need a reset protocol shared across
    tabs.
  - A cumulative count lets every tab latch on its own, catch clips that
    happened while it was hidden, and clear its latch locally.
- **Latches are per tab and are not pushed.** Clearing a clip lamp is
  display state, like an LED on one control surface.
- **A clip means the strip's metered output reached 0 dBFS.** That is the
  meter's top, the same as the Ui24R's clip segment. The engine is float
  internally, so a strip "clip" is a warning, not damage, until the master
  or a file is involved.
- **The top meter is decorative to assistive tech** (`aria-hidden`). The
  master strip already has an accessible fader and clip button.
- **The clock shows HH:MM, not seconds.** A ticking seconds digit in the
  top bar is distracting in peripheral vision.
- **The section picker reuses the label instead of adding a control.** The
  head stays one line, and the label already showed the current section.

## Verification

- `TestMeterCountsClips`: one over counts once, a decaying old peak
  doesn't count, and an over on the right channel counts.
- Headless Chrome with `--fake-sse` and injected frames:
  - A baseline frame with old clips doesn't latch.
  - Growth latches channel 3, group 2 and the master, plus the top lamp.
  - A frame without growth leaves them lit.
  - Clicking channel 3's LED and the top meter clears those two, and group
    2 stays lit.
  - The clock equals local HH:MM, and the screenshot shows the top meter
    painted from injected levels.
- Tour, headless with `TOUR=1`:
  - The 7 sections are listed in order.
  - Piano, Transport and Buses go to steps 26, 3 and 24 with the right
    titles, and Next continues from there.
  - A cropped shot shows the caret beside "WELCOME".
- `go vet ./...` is clean and `go test ./...` is green.

## Notes

- `--fake-sse` replaces the stream instead of joining it. The first version
  joined it, and the server's silent frames repainted over the injected
  levels within 80 ms. Checks that need real pushes (ctl, stale) must run
  without it.

## Next

Closed: N-029, N-030, N-028. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
