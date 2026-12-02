# Session: Network exposure decided: loopback by default, folder-only sources (N-039)

- **Session ID**: `dca248d8-1f41-4dfb-a7da-b3d7dbbf3de2`
- **Date**: 2026-12-01 18:35
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1223-n026-n017-crossfader-panel-midi-seek.md`

## What was asked

Next-list item **N-039**: decide network exposure. `httpAddr` defaulted to
`:8000` (all interfaces) and the source endpoints accepted any filesystem
path (`wav`, `sfont`, `midi`). Any machine on the LAN could drive the
console and point it at any readable file. The item was flagged as a
product decision, so the options went to the user (AskUserQuestion):

- **Bind address**: `127.0.0.1:8000` (chosen) vs keep `:8000` with a
  warning vs keep `:8000` plus an access token for remote clients.
- **Source paths**: all three folder-only, with the WAV text box becoming a
  dropdown (chosen) vs SoundFont/MIDI only vs folder-only for remote
  clients only vs no restriction.

## What was built

### Bind address

- `config/config.go`: default `HTTPAddr` is `127.0.0.1:8000`, with a
  comment on why (no login; LAN use is an explicit opt-in). The `-addr`
  flag help says `:8000` opens the UI to the LAN.
- `config.json` (tracked, and it overrides the default): `httpAddr` is now
  `127.0.0.1:8000` too. Otherwise the code default would never apply here.
- `web/server.go`: the startup log says who can reach the console:
  `Web UI listening (this computer only)` with a hint for tablet use, or a
  `WarnF` that any machine on the network can control it.

### Loopback Host check (added beyond the two choices)

Binding loopback alone doesn't stop DNS rebinding: a page at
`evil.example` re-resolved to 127.0.0.1 sends `Origin` and `Host` both as
`evil.example:8000`, so `sameOriginWrites` (which compares the two) lets
it through. `web/middleware.go` gains:

- `bindsLoopbackOnly(addr)`: explicit loopback IP or `localhost`; `:8000`,
  `0.0.0.0`, a LAN IP or an unparseable address count as LAN mode.
- `isLoopbackHost(hostHeader)`: `localhost` (any case) or a loopback IP,
  with or without port or brackets.
- `loopbackHostOnly`: 403 for a non-loopback `Host`, installed in
  `web.Start` only when `bindsLoopbackOnly(cfg.HTTPAddr)`. It covers GETs
  and the SSE stream too. Off in LAN mode, where a tablet's Host can be any
  name or IP.

### Folder-only file sources

- `mixer/sourcedirs.go` (new): `SourceDirs{Wav []string; Banks, Midi
  string}` with `checkSource(SourceState)`. wav: any Wav root; sfont: the
  bank folder; midi: song in the midi folder **and** bank in the bank
  folder. Empty paths pass through so `SetChannelSource` keeps its own
  "requires a bank path" errors. A nil `*SourceDirs` allows everything.
- `within(dir, path)`: `filepath.Abs` (which cleans) on both sides, then
  `filepath.Rel`. Outside if rel is `.`, `..` or starts with `../`, or is
  absolute (Windows cross-volume). An empty dir allows nothing. A
  doc-comment table covers the traversal and `..x.wav` edge cases.
- `mixer/state.go`: `Console.Dirs *SourceDirs`. `SetChannelSource` checks it
  **first**, before clamping and before any loader stats or opens the file,
  so a disallowed path can't even reveal whether it exists. This is the one
  function the live source API, scene recall and startup defaults all go
  through.
- `audio/engine.go`: `NewEngine` sets `Dirs` from config:
  `Wav: [SamplesDir, RecordingsDir]`, `Banks: SoundbanksDir`,
  `Midi: MidiDir`. It is the app's only Console constructor, so no wiring
  path can forget it. Bare `mixer.NewConsole` (tests, some harness code)
  stays unrestricted.
- `config`: new `SamplesDir` (`samplesDir`, default `samples`).
- `samples/README.md` (new, tracked) in the style of `midifiles/README.md`;
  `.gitignore` gains `samples/*.wav` and `samples/*.WAV`.

### WAV picker

- `web/handlers.go`: `listWavFiles()` scans `samplesDir`, then
  `recordingsDir`, top level, `.wav` in any case. A missing folder is
  silent (normal before the first sample or take). Other errors are
  logged. Also a new `GET /api/wavfiles` endpoint, like
  `/api/soundfonts` and `/api/midifiles`.
- `web/ui/page.go`, `channelstrip.go`: `WavFiles` threads to the strip. The
  text input and Load button are replaced by a `wav-file` select. Option
  labels are `folder/file` (`wavLabel`, last folder segment only), since
  WAVs come from two folders. `wavOptions` keeps the playing WAV listed
  (first) when its file has since left the folder. The `wav` option is
  disabled when there are no WAVs, unless it is the current source.
- `web/assets/app.js`: the `wav-load` click handler is gone (replaced by a
  comment). Choosing `wav` in the source select installs the first file
  immediately, like sfont and midi. A `wav-file` change rebuilds the
  source, guarded so it only fires while the channel is on wav.
- `web/styles/main.styl`: `.src-wav` joins the full-width select rule of
  `.src-sfont, .src-midi`; the old text-input rule is removed.

### Docs

- README: the WAV source mentions `samples/` and `recordings/`; the run
  section shows `-addr :8000` for LAN; a new **Network exposure**
  subsection explains both modes, the Host check and the folder rule; the
  input-validation bullet links to it.
- `tour/steps.go`: the last step mentions `.wav` files in `samples`.
- `arch_test_scripts/ui_server/main.go`: the stale comment about
  `config.json` binding every interface is corrected.

## Design decisions

- **Enforce in `SetChannelSource`, not in the HTTP handler.** Scene recall
  goes through `ApplySceneReport` → `applySource` → `SetChannelSource`, so
  a handler-level check would have needed a second copy for recall. One
  check covers both.
- **nil `Dirs` = unrestricted, but set by `NewEngine`.** Failing closed on
  nil would have broken every mixer test using a SoundFont bank and the
  harnesses. Setting it in the engine constructor keeps the app path safe
  without that cost.
- **Lexical containment, symlinks followed.** `EvalSymlinks` would reject a
  user's own symlinked banks, a common setup for large `.sf2` files. Only
  someone with local write access can plant a link, and nothing remote can
  write into these folders (the recorder picks timestamped names).
- **Recordings are a WAV root**, so a bounce can be played back on a
  channel; samples are listed first because the user put them there on
  purpose.
- **Old scenes**: a scene naming a WAV outside the folders recalls that
  channel silent with the existing "could not be loaded" warning. Banks and
  songs were always picked from their folders, so those scenes are
  unaffected.
- **Host check only in loopback mode**: in LAN mode the Host header is
  whatever the tablet used and can't be listed ahead of time.
- **Not done**: an access token for LAN mode (the user picked loopback over
  it). LAN mode remains unauthenticated by design, but it is now opt-in and
  logged as a warning.
- Case-insensitive macOS paths (`Samples/x.wav`) fail the lexical check;
  accepted as failing closed, since the UI always sends the scanned path.

## Verification

- New tests: `mixer/sourcedirs_test.go` (`TestWithin`,
  `TestSetChannelSourceConfinesPaths` with a hand-built 16-bit WAV, the
  refused swap leaving the earlier source playing, nil `Dirs`
  unrestricted, `TestSceneRecallOutsideFolderWarns`),
  `web/exposure_test.go` (`TestBindsLoopbackOnly`, `TestIsLoopbackHost`,
  `TestListWavFiles`), `web/ui/channelstrip_test.go` (`TestWavSelect`,
  `TestWavOptions`).
- `go vet` clean on touched packages; `go test -race ./...` all pass.
- End to end against `arch_test_scripts/ui_server` (127.0.0.1:8123, a WAV
  staged in `samples/` and removed afterwards): `GET /api/state` 200;
  `Host: evil.example:8123` 403 with the localhost message;
  `/api/wavfiles` listed the staged file; loading it 200;
  `recordings/../godaw.db` and sfont `/etc/passwd` 400 "file is outside
  the allowed folders"; the startup log line read "this computer only".
- Headless Chrome (`arch_test_scripts/ui_shot/shot.mjs`): choosing `wav` on
  channel 6 installed the first file and reloaded; the screenshot shows
  the full-width select on ch 5 and 6, matching the bank and song selects.
  A run that waited inside `--eval` lost the CDP target to the page's own
  reload, so trigger and inspect were split into two runs.
- Pre-existing and left alone: `web/ui/page.go` and `web/ui/transport.go`
  are not gofmt-clean (unrelated field-alignment drift).

## Next

Closed: N-039. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
