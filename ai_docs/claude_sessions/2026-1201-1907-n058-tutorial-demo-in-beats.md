# Session: Tutorial demo plays at the metronome tempo (N-058)

- **Session ID**: `8f9639a4-d843-451f-90a8-9725db76cd7e`
- **Date**: 2026-12-01 19:07
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1901-n023-countin-split-declined.md`

## What was asked

The user first asked for **N-023** (split the tutorial count-in toggle).
It had already been declined in the previous session (`b36dd35`,
`8458fcd`), so the reasons were relayed instead of reopening it. The
user then chose **N-058**: the Listen count-in clicks at the metronome
tempo, but the demo then played the lesson's fixed millisecond step
lengths (melody quarters 400 ms = 150 BPM, chords 900–1200 ms), so the
count-in set a pace the demo didn't follow.

## Decision

Of the item's two options, the first was taken: **scale the demo to the
metronome tempo**, not count Listen in at the demo's first step.

- One tempo setting then drives every count-in and the demo, as N-024
  intended. Counting in at the lesson's pace would have brought back
  N-024's pre-change scheme for Listen only, and Start and Listen would
  count in at different tempos.
- A learner can slow the demo down by slowing the metronome.
- Chord steps were not whole beats at any tempo (900 ms = 2¼ beats at the
  melodies' 400 ms beat). Steps are now **authored in beats**, rather
  than the client scaling `ms` by a reference beat of 400 ms. That keeps
  every step change on a click when the metronome plays along.

## Changes

- `tutorial/lessons.go`: `Step.Ms int "ms"` → `Step.Beats float64 "beats"`.
  `melody()` makes 1-beat steps (2 for a held `-` token). Chord steps went
  900 ms → 2 beats and the closing 1200 ms chord → 4 beats (a full 4/4
  bar, which reads as an ending). The old millisecond scheme is kept in the
  comments. float64 leaves room for half-beat steps later.
- `web/assets/app.js`:
  - `countIn(done)` reads `metroIntervalMs()` first and calls
    `done(intervalMs)` on both paths, toggle off and after the count-in.
    The demo therefore plays at exactly the pace that was clicked, even if
    the BPM input changes mid count-in. `startLesson` ignores the argument.
  - `playDemo` computes `dur = (s.beats || 1) * beatMs`. The early release
    (so repeated notes re-strike) is `min(80, dur/2)`: at 300 BPM a beat is
    200 ms, and a future half-beat step would otherwise sound for 20 ms.
  - The N-023 comment above `countIn()` now notes that its third reason
    (the tempo mismatch) went away with N-058.
- `tutorial/lessons_test.go`: the catalog check now requires `Beats > 0`.
  New `TestStepLengthsInBeats` pins the 1 and 2 beat melody lengths, and
  checks that every built-in step is a whole number of beats.

At the default 120 BPM, melody demos are slightly slower than before
(500 ms per note instead of 400).

Commit: `5ab228f`.

## Verification

- `go vet ./tutorial/ ./web/...` clean, `go test ./tutorial/ ./web/...`
  green, `node --check web/assets/app.js` OK.
- Mutation checks: held-note length 2 → 3 fails
  `TestStepLengthsInBeats`, and a chord at 2.25 beats trips the
  whole-beat check. The file was restored afterwards.
- Headless Chrome via `arch_test_scripts/ui_shot/shot.sh --js`, with
  `fetch` stubbed to timestamp `/api/click` and note-on posts:

  | Setup | Clicks | First note | Step spacing |
  |---|---|---|---|
  | Lesson 1, 200 BPM | 0/302/603/902 ms | 1205 ms | 300 ms |
  | Lesson 1, 90 BPM | ~667 ms apart | 2668 ms | ~667 ms |
  | Lesson 1, 200 BPM, count-in off | none | 2 ms | 300 ms |
  | Lesson 6 (chords), 240 BPM | ~250 ms apart | 1002 ms | 500 ms |
  | Lesson 1, 200 BPM, BPM → 60 at 400 ms | 300 ms apart | 1202 ms | 300 ms |

  No page errors.

## Notes

- `/api/lessons` JSON changed shape (`ms` → `beats`). Its only consumer is
  the embedded `app.js` (`//go:embed` in `web/server.go`), so client and
  server always ship together.
- Phase is still not aligned. While the metronome runs, the count-in
  skips its clicks and the demo runs on browser timers from the button
  press, so it matches the metronome's tempo but not its downbeat. Raised
  as N-059, a sibling of N-057 (record count-in).

## Next

Closed: N-058. Declined: None. Raised: N-059. Deferred: None.
Promoted: None. Moved: None. Updated: N-023.
Full list: `ai_docs/todo/next-list.md`.
