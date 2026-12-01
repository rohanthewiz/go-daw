# Session: UI screenshot harness, one-bar tutorial count-in, rweb v0.5.0 (N-032, N-024, N-040)

- **Session ID**: `17ab68de-4ae1-449a-81c6-8465fc6c52d4`
- **Date**: 2026-12-01 11:17
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1106-synth-presets.md`

## What was asked

`/work-next-list`: work every item on the Next list that doesn't need the
user, committing and pushing after each, with a session wrap every two or
three items. This doc covers the first batch. The run started with a triage.
Skipped because they need the user:

- N-039: network exposure, a product decision
- N-023: "if desired", no recommendation given
- N-021, N-027, N-031, N-046: contingent
- N-005, N-009, N-014, N-049, N-050: live-audio, hardware or listening
  checks

N-032 went first because the other UI items need a way to look at the page.

## What was built

### N-032: headless UI harness (`e76d98e`)

- `arch_test_scripts/ui_server/main.go` sets up the same pieces as `main.go`
  but never calls `Engine.Start`. With no audio device open it makes no sound
  and asks for no mic. It uses a fresh scratch DB and a takes dir in a temp
  folder, listens on `127.0.0.1:8123` by default, and sets the same default
  sources as the app (osc, synth "Piano", SoundFont).
- `arch_test_scripts/ui_shot/shot.mjs` is a small CDP client: Node 22's
  global WebSocket and Chrome, no npm packages. It loads the page and runs
  `--eval` / `--js` snippets, each result printed as one JSON line. It saves a
  PNG (`--full` for the whole page). Page exceptions exit with status 2.
- `arch_test_scripts/ui_shot/shot.sh` builds and starts the server, posts
  `tour.seen` (unless `TOUR=1`) so the welcome balloon doesn't cover the
  console, runs `shot.mjs`, and stops the server by its own PID.
- README Tests section documents it.

### N-024: tutorial count-in is one bar (`ad31bc5`)

- `web/assets/app.js`: `countIn(done)` (the `n` parameter is gone) reads the
  meter through new `metroBeatsPerBar()`. The record count-in now uses the
  same helper, so every count-in on the page is one bar of `#metro-beats`.
- The tooltip (`web/ui/tutorial.go`) and the tour tip (`tour/steps.go`) say
  "one bar" instead of "four".

### N-040: rweb v0.5.0 (`b50be7f`)

- The premise was stale upstream. rweb v0.5.0, already tagged and pushed,
  recovers panics per connection, and `MaxRequestBodySize` refuses an
  over-cap Content-Length with 413 before any handler runs, without
  allocating. go-daw was still on v0.1.26, so the work was a dependency bump:
  - `go.mod`: v0.1.26 → v0.5.0. Builds with no API changes.
  - `web/server.go`: `MaxRequestBodySize: maxRequestBody` (64 KB). rweb's
    default is 100 MB.
  - `web/handlers.go`: `decodeBody` checks `Request().BodyErr()`. Bodies are
    read lazily now, so a failed read shows up as a nil `Body()`.
  - `web/middleware.go`: `recoverPanics` comment updated. The middleware
    stays.
- Plugins rebuilt for the new go.mod (`plugins/*.so` are gitignored).

## Design decisions

- **CDP rather than `chrome --screenshot`.** The one-shot mode waits for a
  page "load" that the open SSE stream never lets settle. The August harness
  got around this by stripping `app.js` and painting a stand-in, so its shots
  showed a fake of the client. Waiting for DOMContentLoaded over CDP plus a
  settle delay runs the real `app.js`, SSE included. It also makes the
  harness a scripted-check tool, not just a camera.
- **`ui_server` duplicates main's default sources instead of sharing
  them.** main is wiring-only by design, and those defaults are the app's,
  not a library's. The "live" source is left out because it needs a capture
  device.
- **Loopback and a side port by default.** `config.json` binds `:8000` on
  every interface, which is likely where a real instance is running. The
  harness overrides it unless `-addr` is passed (`flag.Visit` detects that).
- **Count-in length comes from the meter, read at call time,** the same as
  the tempo. 2/4 gives two clicks, which is short, but it matches the record
  count-in and the metronome's own idea of a bar.
- **64 KB body cap server-wide rather than `rweb.MaxBody` on `/api`.**
  Nothing uploads. The largest body is a source change carrying a file path.
  One server option covers every route, `/events` included.
- **`recoverPanics` kept** even though rweb now recovers handler panics
  itself. It catches first, logs through serr with method, path and stack,
  and answers with the JSON error body the client turns into a toast.

## Verification

- N-032: the harness was run end to end. The default shot shows the real
  console with SSE connected (`conn-dot` live). A shot with the tour skipped
  showed the console clean.
- N-024: a scripted check in headless Chrome stubbed `fetch` to count
  `/api/click` posts. 3/4, 6/8 and 2/4 gave 3, 6 and 2 clicks, each with one
  accent, and countdown text "3 2 1" etc. With the toggle off, Listen gave
  none. `go test ./web/... ./tour/...` green.
- N-040: probes against a scratch `ui_server`. A raw request with
  `Content-Length: 99999999999999` got 413. A 100 KB body and a 100 KB
  chunked body got 413. Bad JSON got 400 with the parse error, and the
  server kept serving. The SSE `meters` event still arrives in Chrome.
  `plugin_smoke` OK, `go vet ./...` clean, `go test ./...` green.

## Notes

- `gofmt -l` still flags `web/ui/page.go` and `web/ui/transport.go`. This was
  already there and left alone, as in the previous docs.
- In the harness the meters stay at zero, because no callback runs. REC and
  CLICK are accepted but silent, and REC takes go to the scratch dir.

## Next

Closed: N-032, N-024, N-040. Declined: None. Raised: N-052. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
