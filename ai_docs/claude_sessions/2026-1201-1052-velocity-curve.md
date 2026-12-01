# Session: Velocity curve for the virtual piano and Web MIDI (N-002)

- **Session ID**: `3ed0aa6a-3c13-4d7b-812a-658b50285e75`
- **Date**: 2026-12-01 10:52
- **Branch**: `main`
- **Previous session doc**: `2026-1118-0719-reliability-pass.md`

## What was asked

Work Next-list item **N-002**: a velocity curve setting for the virtual piano
and Web MIDI input. Before this, both touch-sensitive inputs were linear:
`velFromEvent` mapped strike height to 0.35..1, and MIDI sent `v/127`.

## What was built

A **`Vel:`** select in the piano header, right after the MIDI picker, with
four curves:

| Key      | Shape      | Effect                                        |
|----------|------------|-----------------------------------------------|
| `linear` | v          | Default; identical to the old behavior        |
| `soft`   | v^0.6      | Light touches play louder                     |
| `hard`   | v^1.7      | Full level takes a real dig                   |
| `fixed`  | 0.8        | Touch ignored (matches the computer keys)     |

Power curves keep both endpoints pinned (0→0, 1→1), so a curve never changes
the loudest note, only the effort needed to reach it.

### Files

- `web/ui/piano.go`: `velCurve` type and the `velCurves` table, with a value
  table in the comment. `velCurveAttrs()` renders each option with exactly
  one of `data-gamma` / `data-fixed`. The select sits **outside** `#midi-box`
  on purpose: it also shapes on-screen strike height, and `#midi-box` is
  hidden wherever Web MIDI is unsupported (Safari).
- `web/assets/app.js`: `shapeVel(v)` evaluates the selected option. It is
  called by `velFromEvent` (strike height) and by `onMIDIMessage`
  (`shapeVel(vel / 127)`). The choice is saved to and restored from
  localStorage `vel-curve`.
- `web/ui/piano_test.go` (new): `TestVelCurvesTable` checks that the first
  entry is linear, keys are unique, and each entry is either a positive
  finite gamma or a fixed value in (0, 1]; soft bends up and hard bends down.
  `TestVelCurveAttrs` pins the rendered option markup.
- `tour/steps.go`: the "A hardware keyboard" step gains a Tip about the Vel
  picker.
- `ai_docs/todo/next-list.md`: N-002 closed, N-009 updated.

## Design decisions

- **Curve applied in the browser, not the server.** A velocity curve
  describes the player and their controller (a stiff keybed wants Soft, a
  heavy hand wants Hard). That is per-browser state, like the MIDI device
  pick that already lives in localStorage (`midi-in`). The note API
  (`POST /api/channel/:id/note`, velocity 0..1) is unchanged, and nothing
  goes into bytdb. Scenes describe the mix, not the player.
- **The curve table lives in Go and is rendered as data attributes.** It is
  defined once, pinned by a Go test, and `app.js` holds no copy of it.
- **Only touch-measuring producers are shaped.** Computer keys (0.8) and
  lesson Listen playback (0.7) send constants. A curve over a constant would
  just be a hidden volume knob that moves when the player changes their
  touch setting.
- **`VEL_FLOOR = 1/127`.** Both synths read velocity `<= 0` as "no pressure
  data" and substitute 0.8 (`PolySynth.noteOnVoice`, `SFSynth.NoteOn`). A
  hard curve that rounded a whisper to 0 would make the lightest touch play
  loud, so shaped output is clamped to [1/127, 1]. Hard at MIDI vel 1 gives
  about 0.00026 before the clamp.
- **Unknown saved key → linear.** Setting `select.value` to a missing option
  leaves `selectedIndex` at -1. The client then picks index 0, and the Go
  test guarantees that index is linear. This avoids building a CSS selector
  out of a stored string.
- **The select is not blurred on change**, which matches `#midi-in`. Chrome
  fires `change` on arrow keys for a closed select, so blurring would break
  keyboard-only navigation. A focused select still
  suppresses the computer-keyboard piano (`isTypingTarget`), as the other
  header selects already do.

## Verification

- `go vet ./web/... ./tour/...` clean; `go test ./web/... ./tour/...` green;
  `node --check web/assets/app.js` OK. Checked the comment's value table in
  node.
- Live run of a scratchpad build on `:8000` against the repo's config, with
  scripted checks in the user's Chrome via the extension. A `fetch` wrapper
  captured note posts from synthetic `pointerdown`s at the top, middle and
  bottom of a white key:
  - linear 0.35 / 0.675 / 0.999 (identical to before)
  - soft 0.533 / 0.79 / 1
  - hard 0.168 / 0.512 / 0.999
  - fixed 0.8 / 0.8 / 0.8
- `hard` survived a reload. A bogus saved key (with quote characters) fell
  back to `linear` (selectedIndex 0). No console errors. A screenshot shows
  `Vel: linear` styled like `MIDI: none`.
- Cleanup: removed the `vel-curve` and `__velcheck` keys the test wrote to
  the browser, closed the tab, and stopped the server by its own PID.
- **Not exercised:** the MIDI path with a hardware keyboard. It is one line
  through the same `shapeVel`. Recorded on N-009.

## Notes

- `gofmt -l` still flags `web/ui/page.go` and `web/ui/transport.go`. This
  drift was already there and was noted in the previous doc; left alone.
- `.cats-todo/todos.json` was modified by the user's todo tool (it logged
  this task) and is committed with the rest.

## Next

Closed: N-002. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: N-009.
Full list: `ai_docs/todo/next-list.md`.
