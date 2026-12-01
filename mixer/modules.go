package mixer

import (
	"github.com/rohanthewiz/go-daw/dsp"
	"github.com/rohanthewiz/go-daw/module"
	"github.com/rohanthewiz/serr"
)

// SetModuleParam writes one insert parameter after validating it against the
// module's own declared ParamSpec range. Control plane; every path that sets
// a module parameter from outside data (HTTP, scene recall) goes through
// here, so the validation lives in one place instead of in every plugin.
//
// Why the host clamps rather than trusting each module: plugins are written
// against the UI's slider ranges and reasonably assume they hold. Unclamped,
// one request is enough to break the engine, not just a sound:
//
//   - flanger depth=1e20: its delay-index wrap loop adds the buffer length
//     to a number too large to change, so it never terminates — on the
//     CoreAudio thread, freezing all audio;
//   - bass_xpander drive=0: tanh(0)/0 = NaN into the strip;
//   - delay feedback=2: the echo grows without bound to Inf.
//
// Unknown parameter IDs are rejected rather than forwarded, so a stale tab
// or a typo gets an error instead of a silent no-op.
func SetModuleParam(m module.AudioModule, id string, value float64) error {
	if !dsp.Finite(value) {
		return serr.New("module parameter must be a finite number", "module", m.Name(), "param", id)
	}
	for _, spec := range m.Params() {
		if spec.ID != id {
			continue
		}
		lo, hi := spec.Min, spec.Max
		if lo > hi { // tolerate a spec written max-first
			lo, hi = hi, lo
		}
		m.SetParam(id, clampF(value, lo, hi))
		return nil
	}
	return serr.New("unknown module parameter", "module", m.Name(), "param", id)
}

// SetModuleDefaults puts a newly created module at its declared defaults,
// except for params it shares with an instance already in the console.
// Control plane; call it after Init and before the module joins a chain.
//
// A module type may keep a param in package-level state that every
// instance reads: cross_fader's linked position is one variable in one .so.
// Writing the default through a new instance moves every existing instance
// with it, so adding a second cross_fader mid-fade used to snap the whole
// crossfade back to side A. The module contract has no "shared" flag (adding
// one would change the API every plugin build must match), so sharing is
// inferred: a param the fresh instance already reads with exactly the value
// an existing instance of its type reads is left alone.
//
//	fresh instance reads   same as an existing one?   action
//	───────────────────    ────────────────────────   ──────────────────────
//	shared position 0.7    yes (same variable)         keep: fade undisturbed
//	own "side" 0           no (existing is at 1)       set default
//	own "depth" 1          yes, by coincidence         keep the constructor's
//	                                                   value; it equals a live
//	                                                   instance's, a fine start
//
// With no existing instance every param is set to its default, as before.
func (c *Console) SetModuleDefaults(m module.AudioModule) {
	var existing []module.AudioModule
	for _, ch := range c.Channels {
		for _, e := range ch.Modules() {
			if e.Name() == m.Name() {
				existing = append(existing, e)
			}
		}
	}
	for _, spec := range m.Params() {
		if readsLikeExisting(m, existing, spec.ID) {
			continue
		}
		m.SetParam(spec.ID, spec.Default)
	}
}

// readsLikeExisting reports whether any existing instance reads param id
// exactly as m does.
func readsLikeExisting(m module.AudioModule, existing []module.AudioModule, id string) bool {
	v := m.GetParam(id)
	for _, e := range existing {
		if e.GetParam(id) == v {
			return true
		}
	}
	return false
}
