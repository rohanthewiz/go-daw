# Session: Count-ins and the Listen demo follow the engine's beats (N-060)

- **Session ID**: `06601dd8-657e-48f0-92d2-f371de6bc846`
- **Date**: 2026-12-01 23:19
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1933-n059-n057-countin-on-metronome-grid.md`
  (same conversation)

## What was asked

Next-list item **N-060**, raised earlier in this conversation. The N-059
count-ins planned their start on the metronome's bar line from the one
meter frame read at the button press, then ran fixed timers. A BPM edit,
meter change or tap re-phase during the count-in moved the engine's beats
but not the browser's timers, so the take, lesson or demo started off the
bar line. The Listen demo was also never re-anchored while it played. The
item proposed targeting an engine beat number and re-aiming on every
frame, as the CLICK flash already does.

## Design

```
meter frame {beat, next, bpm, per}            (every ~80 ms)
     │
     ▼
metroFrame ──► metroLast/metroLastAt (for new clocks)
          └──► each schedule in metroFollowers: s.frame(m, at)
                  followFrame: clock ← (t = at + next, b = beat, beatMs, per)
                               or detach (live=false, frozen) if the run ended
                  aim(): one setTimeout at the earliest pending event

event time = clock.t + (event beat − clock.b) · clock.beatMs + offsetMs
```

- **Beat indexes are the engine's.** A frame's `beat` is the 0-based
  index of the next click, and index *i* is accented when *i* % per == 0
  at the current meter (`audio/click.go`, `audio/metronome.go`). The engine
  keeps counting through a tempo change (phase kept) and a re-phase (bar
  position kept). An index therefore still names the same click after
  either; only its time moves.
- **One clock type for both paths.** With the metronome off (or no fresh
  frame), the clock is a browser clock: beat 0 at the press, the BPM
  input's tempo, never re-anchored. That reproduces the old one-bar
  count-in exactly. With the metronome running, the clock is the engine's
  grid and it is `live`.
- **`beatSchedule(clock)`** has `at(beat, offsetMs, fn)`, `cancel()` and
  `frame(m, at)`. It keeps one timer aimed at the earliest pending event and
  re-aims it after every add, every firing and every frame. When the timer
  fires, every due event runs, earliest first (ties in the order added),
  including events a callback adds for the same moment. That is how the
  count-in's last beat hands over to the demo's first note. Each event is
  removed before it runs, so a frame that moves a played beat later can't
  replay it. A schedule follows frames only while it has events on a live
  clock, so finished or cancelled schedules leave `metroFollowers`.
- **`startCountIn(onBeat, done)`** keeps N-059's rule: the start is the
  first bar line at least half a bar from the press. It now holds that
  start as a beat index (`target`). Counted beats run one at a time, each
  scheduling the next. Each first checks that `target` is still a bar line
  and, after a meter change, moves it up to the new meter's next one. It
  moves later only, so the player never gets less warning than the
  countdown showed. The rule "browser clicks only while the metronome is
  off" is still checked at every beat.
- **Detach, don't drop.** A frame with no metro part (stopped), `next ==
  -1`, or a beat index lower than the clock's (a stop and start, whose
  indexes restart at 0) detaches the clock. It is frozen at its last anchor
  and the rest plays out on that grid. After a stop, the browser clicks the
  remaining count-in beats.
- **`scheduleNow(done)`** handles the Count-in box being unchecked. The
  start is the fractional beat of "now", so the demo keeps its offset from
  the clicks but follows tempo changes.
- **Demo release** is still `min(80, half the step)` ms. It is an ms offset
  from the next step's beat, computed at the beat length when the demo
  starts.
- **Considered, not done:** smoothing the per-frame anchor (keeping the
  earliest projection, since frame delivery only adds lateness). Each
  re-aim carries the latest frame's error: up to one audio block (`next`
  counts from the end of the last block), plus how late the frame reached
  the page. That is a few ms, does not accumulate, and the CLICK flash
  already lives with it. The block-quantised start of a posted note offsets
  part of it anyway.

## Changes

- `web/assets/app.js`:
  - The section "count-ins and the demo on the metronome's grid" was
    rewritten. `metroGrid`, `countInPlan` and `runCountIn` (N-059) are
    replaced by `beatTime`/`beatAt`, `newBeatClock`, `followFrame`,
    `beatSchedule`, `startCountIn`, `scheduleNow` and `metroFollowers`. The
    N-059 scheme is kept as a reference comment, and the column-checked
    4/4 diagram was kept.
  - `metroFrame` hands each frame to every follower.
  - REC: `recCountTimers` (timer ids) became `recCount` (a schedule or
    null). It is still the "counting in" flag for the meter paint.
  - Tutorial: `demoTimers` became `demoSched`. `countIn(done)` now passes
    `done(schedule, startBeat)`. `playDemo` schedules each step at its beat
    from the start beat, and `stopDemo` cancels the schedule.
  - Comments updated: the record count-in header, `metroIntervalMs`, the
    tutorial count-in block (N-058's "pace fixed at the press" rule now
    applies only with the metronome off) and the Listen demo block.
- `web/server.go`: the `metroInfo` comment now gives the beat-index
  semantics and the re-anchoring. There is no code change.

Commit: `68297c1`.

## Verification

- `node --check web/assets/app.js` passes and `gofmt -l` is empty.
  `go vet ./web/...` is clean and `go test ./web/... ./tour/ ./tutorial/`
  passes.
- Headless Chrome (`ui_shot/shot.sh --no-shot --fake-sse --js`, scripts in
  the session scratchpad). A fake engine follows the same rules as
  `audio/metronome.go`: phase-keeping tempo change, re-phase one beat from
  now, bar position = index % per. Frames were sent every 80 ms and `fetch`
  POSTs were stubbed and timestamped.

  | Case | Result |
  |---|---|
  | REC 120 4/4, tempo → 90 after 1 beat | beat 8, bar line, 0 ms |
  | REC, tap re-phase after ½ beat | beat 8, bar line, 1 ms |
  | REC, meter 4/4 → 3/4 after 1 beat | beat 9 (3/4 bar line), 1 ms; countdown "3 3 3 2 1" |
  | REC, tempo → 200 just before the start | beat 8, bar line, 4 ms |
  | REC, metronome stopped mid count | browser clicks on beats 6 and 7 (0 ms), start beat 8, 1 ms |
  | REC, metronome restarted mid count | start on the old grid's beat 8, 2 ms |
  | Listen lesson 2 (15 steps), tempo 150 → 100 → 220 | all 15 notes within 5 ms of an engine beat, first on a downbeat |
  | Listen 3/4, tap re-phase mid-demo | all notes within 3 ms |
  | Count-in unchecked, tempo 120 → 80 mid-demo | notes at x.4 beats before and after the change |
  | REC, metronome off, 150 4/4 | clicks 5(A)/400/800/1200 ms, start 1601 ms (unchanged) |
  | REC pressed again mid count; Stop mid demo | no record/start, text cleared; no notes after Stop |

  No page errors.
- In the unchecked-box case, one note read 6.34 instead of 6.4. That was
  the check's own measurement: the beat interval spanning the tempo change
  is longer than either tempo's beat, and the script divided by it.
- Not done: hearing it on the device. N-056 now lists it.

## Next

Closed: N-060. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: N-056.
Full list: `ai_docs/todo/next-list.md`.
