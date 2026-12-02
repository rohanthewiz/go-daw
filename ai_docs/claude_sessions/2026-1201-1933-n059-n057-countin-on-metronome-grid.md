# Session: Count-ins start on the running metronome's bar line (N-059, N-057)

- **Session ID**: `06601dd8-657e-48f0-92d2-f371de6bc846`
- **Date**: 2026-12-01 19:33
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1924-n046-polysynth-phasor.md`

## What was asked

Next-list item **N-059**: since N-058, the tutorial's count-in and Listen
demo use the metronome's tempo but not its phase. While the metronome
runs, `countIn()` skipped its own clicks and timed a bar of `setTimeout`
from the button press, so the demo's notes fell at an arbitrary offset
from the engine's clicks. The item pointed at **N-057**, the same gap in
the record count-in, and proposed starting both on the next downbeat
using the meter frames' `{beat,pos,per,next}`. Both items were done
together because they share one helper. Midway, the user asked for a
`/sess-wrap` once everything was finished.

## Design

```
meter frame (every ~80 ms)                     browser
metro:{beat,pos,per,next,bpm} ──► metroFrame ──► metroLast, metroLastAt (performance.now)
                                                     │
REC press / Start / Listen ──► countInPlan() ──► metroGrid(): roll `next` forward by
                                   │              whole beats to "now" → {beatMs, nextIn, pos, per}
                                   │              (null: off, beat 0, frame > 500 ms old, no bpm)
                                   ▼
                     grid:    first = nextIn, n = beats to the first bar line ≥ ½ bar away
                     no grid: first = 0, n = one bar, beatMs from the BPM input (as before)
                                   │
                              runCountIn(plan, timers, onBeat, done)
                               each beat: click only if !metroOn; onBeat(left)
                               at first + n·beatMs: done(beatMs) → record/start | arm | demo
```

### Which bar line

The take starts on the **first bar line at least half a bar from the
press**. This equals the old one-bar count-in from the press, snapped to
the nearest bar line, so the wait is ½ to 1½ bars (exactly 1 with the
metronome off). Two other readings of "next downbeat" were rejected:

- **Always the very next bar line.** A press just before a bar line would
  start the take with no warning, so the count-in would no longer serve
  its purpose of giving the player a moment to get ready.
- **Wait for the next bar line, then count a full bar.** This always gives
  a clean "4 3 2 1", but adds up to a whole bar of waiting for nothing, up
  to 8 s at 30 BPM in 4/4.

The countdown text shows the beats left until the start and changes on
each engine click. It can therefore exceed the meter: a late press in 4/4
reads "in 5 … in 1". It is also set at once on the press, so a press
gets feedback even when the first counted click is most of a beat away.

### Tempo from the frame

`metroInfo` gains `bpm`, the engine's clamped tempo. The projection needs
the beat length for every beat after `next`, and the BPM input can hold a
half-typed value ("1" on the way to "110") that the engine never received.
The demo's beat length (`done(beatMs)`) also comes from it on the grid path.

### Kept behaviours

- **Metronome off, or no fresh frame** (stream dropped, engine not yet
  started, UI harness): one bar from the press at the input's tempo, with
  clicks posted by the browser, exactly as before.
- **Running metronome owns the clicks.** This is checked at each beat, so
  if the metronome is stopped mid count-in, the browser clicks the remaining
  beats on the same grid, with the accent on bar position 0.
- **Count-in box unchecked**: the start stays immediate even while the
  metronome runs, because the box promises "start on the spot". The demo
  then follows the click's tempo but not its phase.
- **Snapshot plan**: a tempo edit or tap re-phase mid count-in moves the
  engine but not the timers. This is the same rule N-058 set for the demo's
  pace. It was raised as N-060 instead of being solved here.

## Changes

- `web/server.go`: `metroInfo.BPM` (`json:"bpm"`), filled from
  `engine.Metronome().BPM`. The struct comment explains the count-ins'
  use of the frame.
- `web/assets/app.js`:
  - `metroFrame` stores `metroLast`/`metroLastAt` before any early return.
  - New section "count-ins on the metronome's grid": `metroGrid`,
    `countInPlan` (with a column-checked diagram of the two 4/4 cases),
    `runCountIn`, and `METRO_GRID_MAX_AGE_MS = 500`.
  - The REC branch and the tutorial's `countIn()` are now thin callers of
    the shared plan. The previous loops are kept as reference comments, and
    the surrounding comments (record count-in header, `metroIntervalMs`,
    tutorial pace) were updated.
- `web/metronome_test.go`: `TestMetroFrameCarriesTempo` checks that a
  frame is nil while off, carries `{Per: 3, Next: -1, BPM: 96.5}` while on
  with no callback, and reports a clamped 300 for a requested 1000.
- `tour/steps.go`: the REC step says that with the metronome running the
  count-in ends on a bar line and the take starts on a downbeat. The
  Lessons tip says the same.

Commit: `d103fc2`.

## Verification

- `go vet ./...` is clean, `go test ./...` passes, `gofmt -l` is empty,
  and `node --check web/assets/app.js` passes.
- Headless Chrome (`ui_shot/shot.sh --no-shot --fake-sse --js`, script in
  the session scratchpad): a fake engine fed meter frames every 80 ms from
  a known beat origin, and `fetch` POSTs were stubbed and timestamped.

  | Case | Press (beats into bar) | Wait | Start vs bar line | Browser clicks |
  |---|---|---|---|---|
  | REC 120, 4/4 | 0.11 | 3.91 beats | +9 ms | 0 |
  | REC 120, 4/4 | 1.95 | 2.05 beats | +4 ms | 0 |
  | REC 120, 4/4 | 2.90 | 5.10 beats | +1 ms | 0 |
  | REC 90, 3/4 | 0.50 | 2.50 beats | +1 ms | 0 |
  | REC 200, 6/8 | 4.21 | 7.80 beats | +2 ms | 0 |

  - Countdowns changed on the grid's beats, e.g. `in 5@2.9 in 5@3.01 in
    4@0.01 in 3@1 in 2@2.02 in 1@3`.
  - Listen at 200 BPM in 3/4 (press at 1.3) and at 150 BPM in 4/4 (press
    at 3.6): the first note fell on a downbeat (bar position 0.02 and
    0.01), every note was within 7 ms of a beat, and no browser clicks were
    posted.
  - With the metronome stopped mid count-in, the browser clicked bar
    positions 2 and 3 (unaccented) and the take started on the bar line.
  - With the metronome off at 150 BPM: clicks at 5 (accent), 401, 803 and
    1201 ms, and the start at 1602 ms, unchanged from before.
  - With stale frames (none for 700 ms, metronome on): the fallback took
    one bar from the press (1601 ms) with no clicks.
  - No page errors.
- Not done: hearing it on the real device. That check was added to N-056.

## Next

Closed: N-059, N-057. Declined: None. Raised: N-060. Deferred: None.
Promoted: None. Moved: None. Updated: N-056.
Full list: `ai_docs/todo/next-list.md`.
