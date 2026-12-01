// shot.mjs drives headless Chrome over the DevTools protocol (CDP): load a
// page, optionally run JavaScript in it, and save a screenshot. Used against
// arch_test_scripts/ui_server, usually through shot.sh next to this file.
//
// Why CDP and not `chrome --headless --screenshot`: the console page holds an
// SSE stream open (/events, from app.js), and Chrome's one-shot --screenshot
// mode waits for a page "load" that a streaming request keeps from ever
// settling. It hangs until killed; --virtual-time-budget doesn't help. The
// first harness (2026-08-11 restyle) worked around that by stripping app.js
// from a curl'd copy of the page and painting a stand-in, which also meant
// the shot showed a fake of what app.js does. Over CDP nothing waits for
// load: we wait for DOMContentLoaded plus a settle delay, then capture, with
// the real app.js running and its SSE connected.
//
// Needs only Node ≥ 22 (global WebSocket) and Google Chrome; no npm packages.
//
//	node shot.mjs --url http://127.0.0.1:8123/ --out /tmp/x.png
//	              [--width 1440] [--height 900] [--full] [--wait 800]
//	              [--eval 'js expression'] ... [--js file.js] [--no-shot]
//	              [--key ArrowRight] ... [--after 'js expression'] ...
//	              [--preload 'js'] [--fake-sse]
//
// --eval / --js run in order after the settle delay; each may return a
// promise (it's awaited) and each result is printed to stdout as one JSON
// line, so a check can assert on page state. --key then sends real key
// presses (CDP Input events, which do what synthetic KeyboardEvents can't:
// move a focused slider, press a focused button) to whatever has focus, and
// --after scripts run last to read the result.
//
// --preload runs a script in the page before any of its own (CDP
// addScriptToEvaluateOnNewDocument). --fake-sse is a canned preload that
// wraps EventSource so a check can feed the page server events the
// UI-only server can't produce (meter levels, clips, faults, recording).
// The real stream is replaced, not joined (see FAKE_SSE):
//
//	window.__sse({type: "meters", data: {...}})   // to every open stream A script may window.open("/")
// more tabs (popups are allowed) and drive them through the returned window
// objects, which is how multi-tab behavior (SSE pushes) gets checked. Uncaught page exceptions and
// console.error lines are printed to stderr, and an uncaught exception makes
// the exit status 2, so a scripted check fails loudly on a JS error.
import { spawn } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const CHROME = process.env.CHROME ||
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";

// ---- args ----
const opts = { url: "", out: "", width: 1440, height: 900, full: false, wait: 800, shot: true, scripts: [], keys: [], after: [], preload: [] };

// FAKE_SSE replaces EventSource with a stand-in that never connects: the
// page sees an open stream that only ever carries what the check sends, so
// the real (silent) meter frames can't repaint over injected levels. Server
// pushes (ctl, stale) don't arrive with it on; use a real stream for those.
const FAKE_SSE = `(() => {
  const open = [];
  window.EventSource = function (url) {
    const es = { url, readyState: 1, onopen: null, onmessage: null, onerror: null,
      close() { this.readyState = 2; }, addEventListener() {} };
    open.push(es);
    setTimeout(() => es.onopen && es.onopen({}), 0);
    return es;
  };
  window.__sse = (msg) => {
    const data = JSON.stringify(msg);
    const live = open.filter((es) => es.readyState !== 2 && es.onmessage);
    live.forEach((es) => es.onmessage({ data }));
    return live.length;
  };
})();`;
const argv = process.argv.slice(2);
for (let i = 0; i < argv.length; i++) {
  const a = argv[i];
  const next = () => {
    if (i + 1 >= argv.length) die(`${a} needs a value`);
    return argv[++i];
  };
  switch (a) {
    case "--url": opts.url = next(); break;
    case "--out": opts.out = next(); break;
    case "--width": opts.width = +next(); break;
    case "--height": opts.height = +next(); break;
    case "--wait": opts.wait = +next(); break;
    case "--full": opts.full = true; break;
    case "--no-shot": opts.shot = false; break;
    case "--eval": opts.scripts.push(next()); break;
    case "--js": opts.scripts.push(readFileSync(next(), "utf8")); break;
    case "--key": opts.keys.push(next()); break;
    case "--after": opts.after.push(next()); break;
    case "--preload": opts.preload.push(next()); break;
    case "--fake-sse": opts.preload.push(FAKE_SSE); break;
    default: die(`unknown argument ${a}`);
  }
}
if (!opts.url) die("--url is required");
if (opts.shot && !opts.out) die("--out is required (or pass --no-shot)");

function die(msg) {
  console.error("shot.mjs: " + msg);
  process.exit(1);
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// ---- launch Chrome ----
// A throwaway profile: no extensions, no sign-in, nothing from the user's
// real Chrome, and nothing left behind. Port 0 lets Chrome pick a free port;
// it announces the browser endpoint on stderr ("DevTools listening on ws://…").
const profile = mkdtempSync(join(tmpdir(), "godaw-shot-"));
const chrome = spawn(CHROME, [
  "--headless=new",
  "--remote-debugging-port=0",
  `--user-data-dir=${profile}`,
  "--no-first-run",
  "--no-default-browser-check",
  "--hide-scrollbars",
  // Multi-tab checks open more tabs with window.open from an --eval and
  // drive them through the returned window (same origin). The blocker would
  // allow at most one per user gesture, and an awaited fetch ends the gesture.
  "--disable-popup-blocking",
  // Real audio output is irrelevant here (the server never opens a device);
  // this just keeps a stray Web Audio call in app.js from touching hardware.
  "--mute-audio",
  "about:blank",
], { stdio: ["ignore", "ignore", "pipe"] });

let exitCode = 0;
function cleanup() {
  try { chrome.kill(); } catch { /* already gone */ }
  try { rmSync(profile, { recursive: true, force: true }); } catch { /* best effort */ }
}
process.on("exit", cleanup);

const browserWS = await new Promise((resolve, reject) => {
  let buf = "";
  const t = setTimeout(() => reject(new Error("Chrome did not announce a DevTools endpoint in 15s")), 15000);
  chrome.stderr.on("data", (d) => {
    buf += d;
    const m = buf.match(/DevTools listening on (ws:\/\/\S+)/);
    if (m) { clearTimeout(t); resolve(m[1]); }
  });
  chrome.on("exit", (code) => reject(new Error(`Chrome exited early (${code}): ${buf.slice(-500)}`)));
}).catch((e) => die(e.message));

// ---- minimal CDP client ----
// One browser-level socket; page commands are routed with a sessionId from
// Target.attachToTarget({flatten: true}). Replies are matched by id; events
// go to per-method listeners.
const ws = new WebSocket(browserWS);
await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
let nextId = 1;
const pending = new Map();
const listeners = new Map();
ws.onmessage = (ev) => {
  const msg = JSON.parse(ev.data);
  if (msg.id && pending.has(msg.id)) {
    const { resolve, reject } = pending.get(msg.id);
    pending.delete(msg.id);
    if (msg.error) reject(new Error(`${msg.error.message} ${msg.error.data || ""}`));
    else resolve(msg.result);
  } else if (msg.method) {
    for (const fn of listeners.get(msg.method) || []) fn(msg.params);
  }
};
function send(method, params = {}, sessionId) {
  const id = nextId++;
  ws.send(JSON.stringify({ id, method, params, sessionId }));
  return new Promise((resolve, reject) => pending.set(id, { resolve, reject }));
}
function on(method, fn) {
  if (!listeners.has(method)) listeners.set(method, []);
  listeners.get(method).push(fn);
}

try {
  const { targetId } = await send("Target.createTarget", { url: "about:blank" });
  const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
  const page = (m, p) => send(m, p, sessionId);

  // Report what the page itself complains about.
  on("Runtime.exceptionThrown", ({ exceptionDetails: d }) => {
    exitCode = 2;
    const desc = d.exception?.description || d.text;
    console.error(`page exception: ${desc} (${d.url || ""}:${d.lineNumber})`);
  });
  on("Runtime.consoleAPICalled", ({ type, args }) => {
    if (type === "error" || type === "warning") {
      console.error(`console.${type}: ${args.map((a) => a.value ?? a.description).join(" ")}`);
    }
  });

  await page("Page.enable");
  await page("Runtime.enable");
  for (const source of opts.preload) {
    await page("Page.addScriptToEvaluateOnNewDocument", { source });
  }
  await page("Emulation.setDeviceMetricsOverride", {
    width: opts.width, height: opts.height, deviceScaleFactor: 1, mobile: false,
  });

  // DOMContentLoaded, never "load" (see the header comment).
  const domReady = new Promise((res) => on("Page.domContentEventFired", res));
  await page("Page.navigate", { url: opts.url });
  await Promise.race([domReady, sleep(10000)]);
  await sleep(opts.wait);

  const evaluate = async (src) => {
    const r = await page("Runtime.evaluate", {
      expression: src, awaitPromise: true, returnByValue: true, userGesture: true,
    });
    if (r.exceptionDetails) {
      exitCode = 2;
      console.error(`eval failed: ${r.exceptionDetails.exception?.description || r.exceptionDetails.text}`);
    } else {
      console.log(JSON.stringify(r.result.value ?? null));
    }
  };
  for (const src of opts.scripts) await evaluate(src);

  // Real key presses to the focused element. Windows virtual key codes are
  // what Chrome's default actions (slider steps, button activation) key on.
  const VK = { ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40, PageUp: 33, PageDown: 34,
    Home: 36, End: 35, Tab: 9, Enter: 13, " ": 32, Escape: 27 };
  for (const k of opts.keys) {
    const key = k === "Space" ? " " : k;
    const ev = { key, code: key === " " ? "Space" : key, windowsVirtualKeyCode: VK[key] || key.toUpperCase().charCodeAt(0) };
    await page("Input.dispatchKeyEvent", { type: "rawKeyDown", ...ev });
    if (key === " " || key.length === 1) await page("Input.dispatchKeyEvent", { type: "char", text: key, ...ev });
    await page("Input.dispatchKeyEvent", { type: "keyUp", ...ev });
    await sleep(30);
  }
  if (opts.keys.length) await sleep(100);
  for (const src of opts.after) await evaluate(src);
  // Give UI updates triggered by the scripts (transitions, SSE pushes) a
  // moment to land before the capture.
  if (opts.scripts.length) await sleep(Math.min(opts.wait, 400));

  if (opts.shot) {
    let clip;
    if (opts.full) {
      const m = await page("Page.getLayoutMetrics");
      const s = m.cssContentSize || m.contentSize;
      clip = { x: 0, y: 0, width: Math.ceil(s.width), height: Math.ceil(s.height), scale: 1 };
    }
    const { data } = await page("Page.captureScreenshot", {
      format: "png", captureBeyondViewport: opts.full, ...(clip ? { clip } : {}),
    });
    writeFileSync(opts.out, Buffer.from(data, "base64"));
    console.error(`wrote ${opts.out}`);
  }
} catch (e) {
  console.error("shot.mjs: " + e.message);
  exitCode = 1;
}
ws.close();
process.exit(exitCode);
