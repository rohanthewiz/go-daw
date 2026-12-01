# Session: Crossfader panel, MIDI seek bar with own sequencer (N-026, N-017), and the run's end

- **Session ID**: `17ab68de-4ae1-449a-81c6-8465fc6c52d4`
- **Date**: 2026-12-01 12:23
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1212-n022-n033-lesson-stats-solo-bus.md`

## What was asked

This is the ninth and last batch of the `/work-next-list` run.

- **N-026**: a dedicated crossfader control, in place of the auto-generated
  module slider.
- **N-017**: a seek bar for the MIDI player, and a loop toggle that applies
  mid-song. Both needed position-to-message access, which meltysynth keeps
  private, so the item called for vendoring a small sequencer.

The doc also closes out the run as a whole.

## What was built

### N-026: crossfader panel (`59accad`)

- **`web/ui/crossfader.go` (new):** `CrossfaderPanel` renders between the
  console and the piano, only while a cross_fader insert exists.
  - It has a wide horizontal `.xfader` with a centre detent.
  - Its A and B ends list each instance's channel by its Side param.
  - It carries the first instance's `data-target/id/idx/mid/param`.
- **Module sliders:** they now carry `data-module`.
- **`app.js`:**
  - `applyCtl` updates every control matching a param, not just the first.
  - New `mirrorControl` moves twins in the same tab, since a tab skips its
    own echo by key.
  - New `paintXfadeSides`.
- **Value text:** "N% toward B" for `position`, in Go and in JS.

### N-017: own SMF parser and sequencer (`0c09efd`)

- **`audio/source/smf.go` (new): `parseSMF(data, rate)`**
  - It mirrors meltysynth's reader: format 0/1, metrical division,
    running status, tempo map, sysex and meta skipped, tracks merged by
    tick with ties in track order.
  - Timing uses exact integer arithmetic: Σ ticks × µs per quarter, then
    frames through a 128-bit multiply and divide (`math/bits`).
  - Unlike meltysynth, meta and sysex events leave the running status
    alone.
- **`audio/source/midiplayer.go` (rewritten):**
  - The player walks the song itself instead of using
    `meltysynth.MidiFileSequencer`. Messages are dispatched at each 64-frame
    synth block once due.
  - `Seek(sec)` posts ring event `midiEvSeek | frame<<8`.
  - `seekTo` resets the synth, then `song.chase` replays non-note messages
    up to the block-aligned target. A seek while stopped parks the playhead
    in the paused state.
  - The loop flag is read at the song's end.
  - The position is the song position, clamped to the length during the
    tail.
  - The meltysynth sequencer's fields are gone.
- **`web/handlers.go`:** the `seek` transport action (`midiCtlReq.Pos`).
- **`web/ui/channelstrip.go`:** a `.midi-seek` bar.
- **`app.js`:**
  - Dragging previews the position, and releasing posts one seek.
  - `seekUntil` holds off meter frames briefly so the bar doesn't jump
    back.
- **`main.styl`:** green fill for the bar.
- README and the loop comment are updated.

### List

- N-055 raised (Validate): a hands-on pass over the whole run.

## Design decisions

- **The crossfader panel is a second view, not new state.** It reuses the
  module param's address, so posting, pushes, scenes and stale-tab
  protection (mid) all come for free. The strip's module slider stays.
- **Write the parser rather than copy meltysynth's.** Its reader is
  MIT-licensed, but it uses `io.Reader` and binary reads one byte at a
  time. A slice parser with explicit bounds checks is shorter and easier
  to read. Its decisions follow meltysynth's so timing matches, and the
  test proves it.
- **Chase rather than replay notes.** A seek lands between strikes, as tape
  scrubbing does. Restriking held notes would start sustained pads late
  and loud.
- **Seek while stopped parks the playhead.** Play then starts where the
  user put the bar, which is what dragging it means. Stop still rewinds.

## Verification

- **N-026:**
  - `TestCrossfaderPanel`.
  - Headless Chrome with the real plugin:
    - A panel drag reaches the server and both strip sliders.
    - A strip drag mirrors to the panel in the same tab.
    - A change from another tab moves the panel.
    - A Side change moves names between A and B.
  - The screenshot checked out.
- **N-017:**
  - `TestParseSMF`, `TestParseSMFMatchesMeltysynthLength`, `TestChase` and
    `TestMidiPlayerSeek`.
  - `TestMidiPlayerLoopToggleMidSong`, rewritten for the new semantics.
  - `TestSequencerMatchesMeltysynth`: sample-exact over the demo song's
    17 s once meltysynth's truncated block clock (1,333,333 ns per block)
    is replicated on a copy of our timeline.
    - The first envelope-only version showed up to 19% window
      differences. Debugging found two causes:
      1. meltysynth sends boundary-exact messages one block late.
      2. Our float-seconds parser put 1.5 s on frame 71999.
    - Cause 2 was fixed with integer timing. Cause 1 is meltysynth's, and
      our timing is the exact one.
  - `TestMidiPlayerReadNoAllocs` covers a seek too. `-race` is clean.
  - Headless: the seek bar renders at the song length, previews 0:08 on
    drag, posts one `seek` on release, and the server accepts it. The
    harness has no audio callback, so the move itself is covered by the Go
    tests.
- `go vet ./...` is clean and `go test ./...` is green. Plugins were
  rebuilt; `plugin_smoke` is OK.

## Run summary (2026-12-01 `/work-next-list`)

**Closed (33 commits, `e76d98e` … `0c09efd`):**

- N-032, N-024, N-040 (batch 1)
- N-025, N-042, N-004 (batch 2)
- N-053, N-043, N-051 (batch 3)
- N-047, N-048, N-041 (batch 4)
- N-045, N-052, N-044, N-054 (batch 5)
- N-029, N-030, N-028 (batch 6)
- N-015, N-020, N-018, N-019 (batch 7)
- N-022, N-033 (batch 8)
- N-026, N-017 (batch 9)

**Declined:** N-016, moved to Non-goals.

**Raised and closed in the run:** N-052, N-053, N-054.

**Raised and open:** N-055, the hands-on pass.

**Skipped because they need the user:**

- N-039: network exposure is a product decision.
- N-023: whether Listen should ignore the count-in toggle.
- Contingent items: N-021, N-027, N-031, N-046.
- Live, hardware or listening checks: N-005, N-009, N-014, N-049,
  N-050, and now N-055.

## Next

Closed: N-026, N-017. Declined: None. Raised: N-055. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
