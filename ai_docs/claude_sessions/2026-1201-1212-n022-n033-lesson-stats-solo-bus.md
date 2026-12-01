# Session: Lesson record while playing, SOLO and an AFL solo bus (N-022, N-033)

- **Session ID**: `17ab68de-4ae1-449a-81c6-8465fc6c52d4`
- **Date**: 2026-12-01 12:12
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1206-n015-n020-n018-n019-soundfont-fx-presets-drum-labels-midi-pc.md`

## What was asked

Eighth batch of the `/work-next-list` run:

- **N-022**: show a richer per-lesson stats readout while a lesson plays
  (last run vs best).
- **N-033**: add a SOLO key and a solo bus. These were left out of the
  restyle because they needed channel state, master-sum bypass logic and
  scene persistence.

## What was built

### N-022 (`9c89404`)

- **Markup** (`web/ui/tutorial.go`): `#tut-stats` (`aria-live=polite`)
  beside the step counter.
- **Client** (`app.js`):
  - `paintTutStats` shows "best: … · last: … · N×", both idle and during
    a run.
  - `paintTutProgress` sets `data-pace="over"` on the counter once the
    run's misses exceed the best. The counter then turns amber.
  - `verdictText` writes the end-of-run line: "first pass", "new best (was
    …)", "matched your best", or "best still … · last time …". "First
    pass" and "new best" show in green.
- **Removed:** `progressNote`'s suffix on the idle message. The stats line
  shows the same record, in one place. The tour's "Following along" step
  text describes the new readout.

### N-033 (`222ea81`)

- **`mixer/solo.go` (new):**
  - `SoloBus` has `L`/`R` accumulators and its own `dsp.NewLimiter`.
  - `Monitor(out, n, active)` crossfades the interleaved monitor buffer
    from the master to the limited solo bus and back, over one block. Its
    fast path is free when nothing is soloed.
  - The limiter resets when a solo starts from idle. A non-finite guard
    protects the sum.
  - `Console.AnySolo()`.
- **State:**
  - `Channel.Solo`; `ApplyParam("solo")`.
  - `Console.Solo`.
  - `ChannelState.Solo` (omitempty), plus the snapshot and applyStrip
    entries.
- **Engine** (`audio/engine.go` `processBlock`):
  - The solo bus is cleared at the top of each block.
  - Soloed channels' outputs are added to it.
  - After the recorder tap, `con.Solo.Monitor(out, n, anySolo)` runs,
    then the click. The steps are renumbered.
- **UI:**
  - A `.key-row` holds MUTE and SOLO on channel strips; group strips are
    unchanged.
  - The transport has a `#solo-clear` key, server-rendered lit when
    `AnySolo`.
  - `app.js`: the mute click path is generalized to `.solo-btn`.
    `paintSoloClear`. `applyCtl` handles `solo`. The clear-all key clicks
    each lit SOLO.
  - CSS: SOLO is yellow (the Ui24R's solo colour). The transport key
    blinks gently while active.
- Tour tip on the Mute step; README strip bullet.

## Design decisions

- **AFL to the monitor, not solo-in-place.** The item said "solo bus", and
  on a desk that's AFL/PFL feeding the monitors. Solo-in-place would mute
  the other channels in the mix and print that into any recording.
  - The engine already separates monitor from mix: the click is added
    after the recorder tap. The solo switch sits at that same point.
  - The "master-sum bypass" the item mentioned is therefore a monitor-only
    bypass.
- **Post-fader, post-pan, post-mute (AFL).** Soloing a muted channel is
  silent, as on most desks' AFL. PFL would need a pre-fader tap inside
  `Channel.ProcessBlock`.
- **Separate limiter, no master gain on the solo bus.** The master
  limiter's state belongs to the master path. AFL listens at the channel's
  level, independent of the master fader.
- **The top-bar meter still shows the master.** It meters the mix, which
  is what's going to the recording. The lit SOLO key says the speakers
  differ.
- **Solo is saved in scenes**, as the item asked. Many desks leave solo out
  of scenes; this follows the item, and omitempty keeps solo-free scenes
  unchanged.
- **Clear-all clicks each strip's SOLO** instead of calling a new endpoint.
  Pushes, rollback and other tabs then behave the same as for single
  clicks.

## Verification

- **N-022**, in headless Chrome: lesson 1 was driven three times with
  computer-key events (flawless, then 2 misses, then flawless).
  - Run 1: "first pass" in green.
  - Run 2: amber pace, then "best still flawless · last time flawless".
  - Run 3: the record shows during the run, then "matched your best".
  - At idle, the record sits next to a plain description.
- **Engine tests** (no device; `processBlock` driven directly):
  - `TestSoloChangesMonitorNotMix`. Without a solo the monitor equals the
    master. Soloing silent channel 2 gives a silent monitor while the
    master keeps channel 1. Soloing channel 1 gives a monitor equal to the
    master (under the limiter). Clearing returns to the master.
  - `TestSoloCrossfadeHasNoStep`: no jump at the switch, and the fade
    completes within the block.
- **`TestSceneSolo`**: no solo key in solo-free scenes, and recall sets
  and clears solos per channel.
- **Headless Chrome:**
  - Solo keys light, and the transport key lights and clears all.
  - A solo POSTed as another tab lights the key and the indicator, and
    unsolo clears both.
  - After a reload, the server renders the solo lit.
  - Scene save/recall restores it.
  - The screenshot shows SOLO yellow beside a red MUTE, and the lit top-bar
    SOLO.
- `go vet ./...` is clean and `go test ./...` is green. Plugins were
  rebuilt; `plugin_smoke` is OK.

## Notes

- Hearing solo on real speakers is part of the hands-on pass to raise at
  the end of this run.

## Next

Closed: N-022, N-033. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
