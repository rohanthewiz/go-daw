#!/usr/bin/env bash
# shot.sh — screenshot (and optionally script) the go-daw console UI without
# opening an audio device.
#
#   arch_test_scripts/ui_shot/shot.sh OUT.png [shot.mjs args...]
#   arch_test_scripts/ui_shot/shot.sh --no-shot --eval 'document.title'
#
# Steps:
#   1. build arch_test_scripts/ui_server (the real web UI over a console
#      whose engine is never started: no sound, no mic prompt) into a temp dir
#   2. start it on 127.0.0.1:$PORT (default 8123) against a fresh scratch DB
#   3. run shot.mjs (headless Chrome over CDP) at http://127.0.0.1:$PORT$URL_PATH
#   4. stop the server (by its own PID only) and remove the temp dir
#
# State to set up before the shot (mutes, pans, a module) goes in --eval
# snippets that call the API from inside the page, e.g.
#   --eval "fetch('/api/channel/1/param',{method:'POST',
#           headers:{'Content-Type':'application/json'},
#           body:JSON.stringify({param:'mute',value:1})}).then(r=>r.status)"
# followed by --eval 'location.reload()' if the change only shows after a
# server render. Several --eval run in order; each result prints as JSON.
#
# A fresh DB has never seen the tour, so the welcome balloon opens over the
# console. TOUR=1 keeps it; by default the tour.seen setting is posted first
# so the shot shows the console itself. tour.seen holds the tour catalog
# version the reader last finished (N-027), so the default posts the current
# one, read from the page; TOUR_SEEN=N posts N instead, to shot a returning
# reader of version N (the tour then opens on whatever was added since).
#
# Run from anywhere; paths resolve from the repo root so plugins/ and
# soundbanks/ load as in the app. Environment: PORT, URL_PATH, CHROME, TOUR,
# TOUR_SEEN.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$here/../.." && pwd)"
port="${PORT:-8123}"
url_path="${URL_PATH:-/}"

args=()
if [[ $# -gt 0 && "$1" != --* ]]; then
  args+=(--out "$1")
  shift
fi
args+=("$@")

tmp="$(mktemp -d -t godaw-shot)"
server_pid=""
cleanup() {
  if [[ -n "$server_pid" ]] && kill -0 "$server_pid" 2>/dev/null; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT

# Build first so the PID we hold is the server itself, not `go run`'s parent
# (killing that would orphan the server on the port).
(cd "$root" && go build -o "$tmp/ui_server" ./arch_test_scripts/ui_server)

(cd "$root" && exec "$tmp/ui_server" -addr "127.0.0.1:$port" -db "$tmp/ui.db") \
  >"$tmp/server.log" 2>&1 &
server_pid=$!

# Wait for the port (up to ~10 s); show the server log if it never comes up.
for _ in $(seq 1 100); do
  if curl -fsS -o /dev/null "http://127.0.0.1:$port/api/state" 2>/dev/null; then
    break
  fi
  if ! kill -0 "$server_pid" 2>/dev/null; then
    echo "ui_server exited:" >&2
    cat "$tmp/server.log" >&2
    exit 1
  fi
  sleep 0.1
done

if [[ "${TOUR:-0}" != "1" ]]; then
  # The overlay renders the catalog version as data-version (the only
  # data-version on the page); posting it marks every step as seen. A fixed
  # "1" would only cover the original tour and open a what's-new run over
  # the shot once a later version adds steps.
  seen="${TOUR_SEEN:-}"
  if [[ -z "$seen" ]]; then
    seen="$(curl -fsS "http://127.0.0.1:$port/" | grep -o 'data-version="[0-9]*"' | head -1 | tr -dc '0-9' || true)"
  fi
  # No Origin header, so the same-origin write check lets it through (it
  # only refuses requests a browser marks as cross-site).
  curl -fsS -o /dev/null -X POST -H 'Content-Type: application/json' \
    -d "{\"key\":\"tour.seen\",\"value\":\"${seen:-1}\"}" "http://127.0.0.1:$port/api/setting"
fi

node "$here/shot.mjs" --url "http://127.0.0.1:$port$url_path" "${args[@]}"
