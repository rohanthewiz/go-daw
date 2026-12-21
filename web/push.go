package web

import (
	"strings"

	"github.com/rohanthewiz/go-daw/mixer"
	"github.com/rohanthewiz/go-daw/module"
	"github.com/rohanthewiz/rweb"
)

// Console state push: every control change a tab makes is broadcast to every
// open tab over the same SSE hub as the meters, so a second browser (or a
// tablet used as a control surface) follows along instead of showing what
// the console looked like when it last loaded.
//
//	tab A                       server                         tab B
//	─────                       ──────                         ─────
//	POST /api/channel/3/param ─► apply (atomic cell) ─► 200
//	  X-Tab-Id: a1                │
//	                              └─ hub "ctl" {src:a1, ch:[{t:ch,id:3,p:pan,v:.4}]}
//	                                     │                    │
//	                    ◄────────────────┘                    └──► move the pan slider
//	  skip the control it just sent                                (no POST back)
//	  (its own echo), apply the rest
//
// Three event types ride the hub besides "meters":
//
//	"ctl"   {src, ch: [ctlChange...]}   a control's new value
//	"note"  {src, ch, note, on}         a piano key went down or up
//	"stale" {src, what}                 structure changed: what = "layout"
//	                                    (source, modules, scene recall; other
//	                                    tabs must reload) or "scenes" (the
//	                                    saved-scene list; tabs refetch it)
//
// Design choices:
//   - Changes, not snapshots. The channel has no getter for most params
//     (ApplyParam writes atomic cells), so the server echoes what it applied,
//     clamped where the handler clamps. A tab that missed events (hidden, so
//     its stream was closed) resyncs by reloading, which the "stale" toast
//     and the visibility handler cover.
//   - The originating tab is named in `src` (the X-Tab-Id header app.js sends
//     with every POST, or the play socket's hello for notes: play.go)
//     instead of being left out of the broadcast. A linked
//     module param changes controls in the *same* tab (another channel's
//     cross_fader), so that tab needs the event too; it only skips the one
//     control it sent, which it already shows and may still be dragging.
//   - Missed events are detected, not replayed. "ctl" and "stale" carry a
//     generation number (gen) that "meters" frames repeat, all broadcast
//     under pushMu so each client's queue sees them in gen order. A tab
//     whose last event gen differs from a meter frame's gen missed something
//     (its stream was closed while hidden, or its queue overflowed) and says
//     so once, rather than showing a stale control as current.
//   - Structural changes are announced, not pushed. Rebuilding a strip from
//     a push would duplicate the server's rendering in JS; the page already
//     reloads for these in the tab that made them.

// ctlChange is one control's new value as every tab should show it. The
// fields mirror the data attributes app.js addresses controls by:
// data-target, data-id, data-idx, data-param.
type ctlChange struct {
	T     string  `json:"t"`             // "ch" | "grp" | "master" | "src" | "mod"
	ID    int     `json:"id,omitempty"`  // channel or group number (1-based); 0 for master
	Idx   int     `json:"idx"`           // module chain index (t == "mod" only; 0 is a real index)
	Mid   uint64  `json:"mid,omitempty"` // module instance ID (t == "mod"); tabs address inserts by it
	Param string  `json:"p"`             // param name (data-param), or "group" for bus routing
	V     float64 `json:"v"`
}

// maxTabIDLen bounds the X-Tab-Id echo. app.js sends a short random token;
// anything longer is not ours and is dropped rather than relayed to every tab.
const maxTabIDLen = 32

// tabID returns the sending tab's token, or "" when absent or malformed
// (curl, scripts). "" is never a real tab's ID, so no tab skips anything.
func tabID(ctx rweb.Context) string {
	return filterTabID(ctx.Request().Header("X-Tab-Id"))
}

// filterTabID keeps id only if it looks like app.js's token: lowercase
// base-36, at most maxTabIDLen bytes.
func filterTabID(id string) string {
	if len(id) > maxTabIDLen || strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		return ""
	}
	return id
}

// pushCtl broadcasts control changes made by the request in ctx.
// BroadcastAny never blocks: a client whose buffer is full just misses the
// event (and is evicted if it stays full, see the hub's MaxDropped).
//
// gen counts every change even when no tab is listening: the tab that
// matters most for the gap check is the only one, back from being hidden.
func (srv *Server) pushCtl(ctx rweb.Context, changes ...ctlChange) {
	if len(changes) == 0 {
		return
	}
	src := tabID(ctx)
	srv.pushMu.Lock()
	defer srv.pushMu.Unlock()
	srv.gen++
	if srv.hub.ClientCount() == 0 {
		return
	}
	srv.hub.BroadcastAny("ctl", struct {
		Src string      `json:"src"`
		Gen uint64      `json:"gen"`
		Ch  []ctlChange `json:"ch"`
	}{src, srv.gen, changes})
}

// pushNote broadcasts a piano key event so other tabs can light the key.
// Notes carry no gen: a missed key light is gone a moment later anyway,
// and counting notes would make every lost one look like a missed control.
//
// src is the playing tab's ID, passed in rather than read from a request:
// notes arrive over the play socket too (play.go), which names its tab once
// when it opens rather than on every message.
func (srv *Server) pushNote(src string, ch, note int, on bool) {
	if srv.hub.ClientCount() == 0 {
		return
	}
	srv.hub.BroadcastAny("note", struct {
		Src  string `json:"src"`
		Ch   int    `json:"ch"`
		Note int    `json:"note"`
		On   bool   `json:"on"`
	}{src, ch, note, on})
}

// Values of pushStale's what.
const (
	staleLayout = "layout" // strips changed shape: reload to see it
	staleScenes = "scenes" // only the saved-scene list changed
)

// pushStale tells other tabs the console's structure changed under them.
func (srv *Server) pushStale(ctx rweb.Context, what string) {
	src := tabID(ctx)
	srv.pushMu.Lock()
	defer srv.pushMu.Unlock()
	srv.gen++ // counted with no listeners too, as in pushCtl
	if srv.hub.ClientCount() == 0 {
		return
	}
	srv.hub.BroadcastAny("stale", struct {
		Src  string `json:"src"`
		Gen  uint64 `json:"gen"`
		What string `json:"what"`
	}{src, srv.gen, what})
}

// boolV is the 0/1 form toggles travel as.
func boolV(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

// linkedParam is one module instance's reading of a param, taken before a
// change so the after-reading can show which instances it moved.
type linkedParam struct {
	ch, idx int
	mid     uint64
	m       module.AudioModule
	before  float64
}

// sameTypeParams reads param id on every module named name, across all
// channels. A module type can share state between instances (cross_fader's
// package-level position: one .so, one variable), and nothing in the module
// contract declares that. Reading every instance before and after a set
// finds the linked ones without plugins having to say so.
func sameTypeParams(con *mixer.Console, name, id string) []linkedParam {
	var out []linkedParam
	for _, ch := range con.Channels {
		mods, ids := ch.ModulesWithIDs()
		for i, m := range mods {
			if m.Name() == name {
				out = append(out, linkedParam{ch: ch.ID, idx: i, mid: ids[i], m: m, before: m.GetParam(id)})
			}
		}
	}
	return out
}

// moduleParamChanges lists the instances whose reading of id moved, the one
// that was set included (its value read back, so the module's own clamping or
// quantizing shows in every tab).
func moduleParamChanges(readings []linkedParam, id string) []ctlChange {
	var out []ctlChange
	for _, r := range readings {
		if v := r.m.GetParam(id); v != r.before {
			out = append(out, ctlChange{T: "mod", ID: r.ch, Idx: r.idx, Mid: r.mid, Param: id, V: v})
		}
	}
	return out
}
