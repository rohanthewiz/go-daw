# Session: 0 dBFS source levels, bank cache release, recorder gaps as silence (N-047, N-048, N-041)

- **Session ID**: `17ab68de-4ae1-449a-81c6-8465fc6c52d4`
- **Date**: 2026-12-01 11:41
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1134-n053-n043-n051-n016-module-ids-readme.md`

## What was asked

This is the fourth batch of the `/work-next-list` run. It covers three backend
items from the reliability pass:

- **N-047**: a source level of exactly 0 dBFS recalls as the type's default.
- **N-048**: `bankCache` pins every SoundFont ever loaded.
- **N-041**: recorder overruns are spliced out, which shifts the rest of the
  take.

## What was built

### N-047: `SourceState.LevelSet` (`e4ce63b`)

- `mixer/state.go`:
  - New field `LevelSet bool json:"levelSet,omitempty"`, with a
    `levelGiven()` helper (LevelSet, or a nonzero LevelDB).
  - `captureSource` sets the flag on every captured level.
  - `SetChannelSource` clamps and uses the level when it was given. It
    falls back to the type default (-18/-12/-6) only when it wasn't.
- gofmt also realigned `ChannelState` (whitespace only; that drift was
  already there).

### N-048: weak bank cache (`28610ce`, list entry `b966ac2`)

- `audio/source/soundfont.go`:
  - `bankCache` is now a `map[string]weak.Pointer[meltysynth.SoundFont]`.
    `loadBank` returns the live copy, or reparses when the bank has been
    collected.
  - `runtime.AddCleanup(sf, dropCollectedBank, key)` removes the entry,
    but only if that entry is still dead.
  - New `bankCached(path)` for tests.
- The comment has a diagram of which references are strong and which is
  weak.

### N-041: gaps as silence (`7c6c895`)

- `record/ringbuf.go`:
  - **Open gap.** Each drop records the gap's position and length
    (`gapPos/gapLen`). Consecutive drops grow the same gap.
  - **Markers.** The next accepted push publishes a marker into a
    64-entry SPSC queue (`marks`, `markW/markR`), before it publishes its
    own samples.
  - **`Pop`** now returns `(n, silence)`. It stops at a marker and hands
    out the silence once.
  - **`TrailingGap()`** returns a gap that no later push closed.
  - **Full queue.** When the queue is full, the gap falls back to splicing
    and is counted in `Spliced()`.
- `record/recorder.go`:
  - The drain writes `silence` through new `wavWriter.writeSilence`, and
    writes the trailing gap after the final flush.
  - `Push` counts frames for dropped blocks too. `Seconds` (and therefore
    `Stop`) subtracts the spliced ones.
  - `Start` now wraps `start(dir, rate, ringSamples)`, so tests can force
    overruns.
- The UI toast says "written as silence". The README recording bullet was
  updated.

## Design decisions

- **A flag, not `*float64`, for N-047.** Two kinds of caller would change
  meaning under a pointer, so both still work as-is:
  - Callers that fill only `LevelDB` (main's startup sources, the smoke
    scripts, a test).
  - Scenes saved before the flag existed.
  A scene saved earlier at exactly 0 dB had already lost its level to
  `omitempty`, so nothing could recover it anyway.
- **Weak pointers rather than refcounts for N-048.** Each source's
  Synthesizer is already a strong reference to its bank. With weak cache
  entries, "no channel uses this bank" becomes "the bank is garbage", and
  the source-swap paths need no change. A bank chosen again before the
  next GC is still a cache hit.
  - Page renders are safe: `drumKitOptions` only asks about the bank of a
    channel whose source is a SoundFont. Every other channel passes "", so
    a render never reparses a bank nobody holds.
- **Markers are published before samples.** For N-041, a consumer loads
  `w`, then the markers. So any sample it can see past a gap has its
  marker visible too, and it never reads across a gap.
- **Splicing is kept only as an overflow fallback.** It applies when 64
  separate drop episodes are waiting unread, and it is counted.

## Verification

- `TestSceneRoundTripZeroDBLevel`: a JSON round trip at 0 dBFS for osc and
  synth, plus the default, LevelDB-only, clamped and explicit-0 cases. It
  fails when `levelGiven` ignores the flag.
- `TestBankCacheReleasesUnusedBanks` uses GeneralUser-GS:
  - The bank is shared and survives GC while in use.
  - It is freed and its entry dropped once unreferenced, then reloads on
    demand.
  - With the cache temporarily pinning banks, it fails.
- `TestRingGapsBecomeSilence` covers the stream order with silence,
  merged trailing gaps, and the splice fallback once the marker queue is
  full.
- `TestRecorderKeepsTimelineThroughDrops`:
  - Three bursts of 20 blocks go into a 1024-sample ring, with 60 ms pauses.
  - Every block must sit at its own offset, as itself or as silence. The
    silent-block count must equal `Dropped()`, and the duration must
    include the silence.
  - The first version passed even with markers ignored: every drop came
    in one trailing run. The bursts fixed that, and the test now fails
    with markers ignored.
- `go test -race ./record` passes (3 repeats), `go test ./...` is green and
  `go vet ./...` is clean.

## Notes

- **A list-edit mistake was found and repaired.** Closing N-051 in
  `ec9f415` cut from N-051 to the next section header, which silently
  dropped N-052 from Open. It surfaced when the N-048 list edit failed on
  the missing anchor, so `28610ce` went out without its list entry.
  - `b966ac2` restored N-052 unchanged, with a note, and recorded N-048.
  - A check confirmed that every ID from N-001 to N-053 appears exactly
    once.
  - List edits now go through a helper that bounds each item by the next
    item or section header, and checks that every ID appears once before
    saving.

## Next

Closed: N-047, N-048, N-041. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: N-052 (restored after an accidental
removal). Full list: `ai_docs/todo/next-list.md`.
