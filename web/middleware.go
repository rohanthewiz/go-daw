package web

import (
	"fmt"
	"net"
	"net/url"
	"runtime/debug"
	"strings"

	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/rweb"
	"github.com/rohanthewiz/serr"
)

// recoverPanics turns a panicking handler into a logged 500.
//
// This process is also the audio engine: a panic in any request goroutine
// would take the console, every open tab, and an in-progress recording
// (unfinalized header) down with it. Panics reachable from a request are
// real — decoding a malformed WAV used to divide by zero — and the right
// blast radius for one is that request.
//
// Since v0.5 rweb recovers too: around each handler, and per connection as a
// backstop for its own parsing and writing. This middleware stays because it
// catches first, logs through serr with the method, path and stack in one
// line, and answers with the JSON error body the client's toast shows.
//
// It must be the first middleware so it wraps everything after it.
func recoverPanics(ctx rweb.Context) (err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.LogErr(serr.New("request handler panicked",
				"method", ctx.Request().Method(), "path", ctx.Request().Path(),
				"panic", fmt.Sprint(r), "stack", string(debug.Stack())))
			err = ctx.WriteError(serr.New("internal error (logged on the server)"), 500)
		}
	}()
	return ctx.Next()
}

// sameOriginWrites rejects state-changing requests that a browser reports as
// coming from another site.
//
// Every control in this app is a JSON POST from its own page. rweb does not
// check Content-Type, so without this any web page the user visits could
// fire "no-cors" text/plain POSTs at the console — rename scenes, start a
// recording, load files by path. Browsers attach Origin (and Sec-Fetch-Site)
// to cross-origin POSTs and pages cannot forge them, so comparing Origin's
// host with the request's Host is a sufficient CSRF check here, with no
// tokens to thread through the UI.
//
// Requests without an Origin header (curl, scripts, the smoke tests) are
// let through: they are not a browser acting on a user's behalf. GETs are
// read-only and never checked.
func sameOriginWrites(ctx rweb.Context) error {
	req := ctx.Request()
	if req.Method() == "GET" || req.Method() == "HEAD" || req.Method() == "OPTIONS" {
		return ctx.Next()
	}
	if req.Header("Sec-Fetch-Site") == "cross-site" {
		return ctx.WriteError(serr.New("cross-site request refused"), 403)
	}
	if origin := req.Header("Origin"); origin != "" {
		// Compare against the Host *header*. rweb's req.Host() is parsed
		// from the request-line URL, which for ordinary (origin-form)
		// requests is just the path, so it reads "localhost" regardless of
		// how the page was reached and would reject every legitimate POST.
		u, err := url.Parse(origin)
		if err != nil || u.Host != req.Header("Host") {
			return ctx.WriteError(serr.New("cross-origin request refused", "origin", origin), 403)
		}
	}
	return ctx.Next()
}

// bindsLoopbackOnly reports whether a listen address accepts connections
// from this machine only: an explicit loopback IP ("127.0.0.1:8000",
// "[::1]:8000") or "localhost". An empty host (":8000"), "0.0.0.0" or a LAN
// IP means other machines can connect. An unparseable address counts as not
// loopback, so the caller takes the more cautious, LAN-mode path.
func bindsLoopbackOnly(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isLoopbackHost reports whether a Host header value names this machine:
// "localhost" or a loopback IP, with or without a port. Anything else,
// including an empty header, is not.
func isLoopbackHost(hostHeader string) bool {
	host := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = h
	}
	// A bare IPv6 literal without a port keeps its brackets ("[::1]").
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackHostOnly refuses any request whose Host header isn't a loopback
// name. Installed only when the server binds loopback (N-039).
//
// Binding 127.0.0.1 keeps other machines out, but not a page in this
// machine's own browser, via DNS rebinding: evil.example first resolves to
// the attacker, then to 127.0.0.1, and the page's requests reach the
// console as same-origin. Origin and Host both read "evil.example:8000", so
// sameOriginWrites (which compares the two) lets them through. A rebinding
// page cannot change the Host header, though: the browser fills it from
// the URL. So when the server is local-only, requiring a loopback Host
// closes the hole for reads (GET /api/state) as well as writes.
//
//	browser tab at http://evil.example:8000  ──►  127.0.0.1:8000
//	   Host: evil.example:8000                   refused here (403)
//	browser tab at http://localhost:8000     ──►  127.0.0.1:8000
//	   Host: localhost:8000                      allowed
//
// In LAN mode (":8000") this check is off. There the Host is whatever name
// or IP the tablet used, which can't be listed ahead of time.
func loopbackHostOnly(ctx rweb.Context) error {
	if !isLoopbackHost(ctx.Request().Header("Host")) {
		return ctx.WriteError(serr.New("host not allowed: this console only answers to localhost (start with -addr :8000 for LAN access)"), 403)
	}
	return ctx.Next()
}
