# Session: Tutorial count-in split declined (N-023)

- **Session ID**: `52c531a8-4ce7-4dab-a34e-7e5af2b72c3b`
- **Date**: 2026-12-01 19:01
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1856-n021-engine-beat-clock.md`

## What was asked

Next-list item **N-023**: "Split the count-in toggle 'if desired': Listen
keeps its count-in while Start obeys the setting (one line at the
`countIn()` gate)." Raised in `2026-0731-1728-tutorial-countin-toggle`,
which had put the toggle inside `countIn()` on purpose so Start and Listen
share one gate.

## Premise check

The item was conditional, so its premise was re-checked against today's
code before asking:

- **Start is untimed.** The checker counts misses only; `tutProg.dataset.pace`
  compares misses against the best run, not timing. The count-in before
  Start is a "get ready" cue with no effect on grading.
- **Listen's count-in no longer sets the demo's pace.** Since N-024,
  `countIn()` clicks one bar of `metroBeatsPerBar()` at `metroIntervalMs()`
  (metronome BPM, 120 by default). The demo then schedules each step at its
  lesson `ms`: `melody()` quarters are 400 ms (150 BPM), held notes 800 ms,
  chord steps 900–1200 ms (`tutorial/lessons.go`). So the clicks set a tempo
  the demo then ignores.
- **The tooltip promises both.** `web/ui/tutorial.go` titles the checkbox
  "Count in one bar … before a lesson or demo begins".

## Decision

The user chose **close, don't split** (offered as the recommendation, next
to "split as written" and "close and fix the mismatch now"). Reasons:

- Clicks before a demo after unchecking Count-in would read as the setting
  not taking (the original session's rationale).
- The tooltip covers both buttons.
- Keeping Listen's count-in would not buy what the split assumed: it does
  not establish the demo's tempo.

The tempo mismatch is a separate defect, raised as N-058 instead of fixed
here.

## Changes

- `web/assets/app.js`: the comment above `countIn()` now records that the
  split was considered and declined (N-023), and why, so the one-line
  change isn't proposed again. No behavior change.
- `ai_docs/todo/next-list.md`: N-023 moved to Non-goals; N-058 raised.

## Verification

- `node --check web/assets/app.js`: OK.

## Next

Closed: None. Declined: N-023. Raised: N-058. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
