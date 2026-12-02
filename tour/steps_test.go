package tour

import (
	"strings"
	"testing"
)

// TestCatalogInvariants checks what the client assumes about every step: it
// always has something to render, its placement hint is one the balloon
// positioner understands, and a placement hint is never attached to a step
// with nothing to place against.
func TestCatalogInvariants(t *testing.T) {
	places := map[string]bool{"": true, "below": true, "above": true, "right": true, "left": true}

	for _, s := range Steps() {
		if s.Section == "" || s.Title == "" || s.Body == "" {
			t.Errorf("step %q: missing section, title, or body", s.Title)
		}
		if !places[s.Place] {
			t.Errorf("step %q: unknown placement %q", s.Title, s.Place)
		}
		if s.Target == "" && s.Place != "" {
			t.Errorf("step %q: placement %q on a step with no target", s.Title, s.Place)
		}
		// A targetless step renders as a centered card, which only reads well
		// as an opening or closing remark — one buried mid-tour would look
		// like a spotlight that failed to land.
		if s.Target == "" && s.Section != "Welcome" && s.Section != "Next" {
			t.Errorf("step %q: targetless card outside the Welcome/Next sections", s.Title)
		}
	}
}

// TestActionInvariants checks what the client assumes about a verifiable ask:
// it has copy to render, a detector the client implements, and something to
// watch. The last one is the trap — Do.Sel defaults to the step's Target, so an
// ask on a targetless step with no Sel of its own would watch nothing and could
// never be ticked.
func TestActionInvariants(t *testing.T) {
	for _, s := range Steps() {
		if s.Do == nil {
			continue
		}
		if s.Do.Ask == "" {
			t.Errorf("step %q: action with no ask", s.Title)
		}
		if !DoKinds(s.Do.Kind) {
			t.Errorf("step %q: unknown action kind %q", s.Title, s.Do.Kind)
		}
		if s.Watch() == "" {
			t.Errorf("step %q: action has nothing to watch (no Do.Sel, no Target)", s.Title)
		}
	}
}

// TestActionsSurviveReload pins the reason count/value exist as separate kinds
// from click/edit. The three actions below reload the page as they complete
// (rebuilding a source, adding a module, saving a scene), which destroys any
// listener watching for the interaction — so those steps must be authored with
// a baseline-comparing kind, whose evidence is still on the page afterwards.
func TestActionsSurviveReload(t *testing.T) {
	reloads := map[string]bool{
		"Src: where the sound comes from": true,
		"Modules: the plugin chain":       true,
		"Scenes: the console's memory":    true,
	}
	for _, s := range Steps() {
		if !reloads[s.Title] {
			continue
		}
		if s.Do == nil {
			t.Errorf("step %q: expected a verifiable action", s.Title)
			continue
		}
		if s.Do.Kind != DoCount && s.Do.Kind != DoValue {
			t.Errorf("step %q: action kind %q cannot survive the reload this step causes; want %q or %q",
				s.Title, s.Do.Kind, DoCount, DoValue)
		}
	}
}

// TestTitlesAreUnique guards the key the client stores completed asks under.
// Two steps sharing a title would share a checkbox — ticking one would tick the
// other, and the baseline one step snapshotted would be read by the other.
func TestTitlesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range Steps() {
		if seen[s.Title] {
			t.Errorf("duplicate step title %q; titles key per-step client state", s.Title)
		}
		seen[s.Title] = true
	}
}

// TestSectionsAreContiguous pins the grouping the balloon header relies on:
// section names label runs of steps, so a name that reappears after another
// section would show the reader "Transport" twice with a gap between.
func TestSectionsAreContiguous(t *testing.T) {
	seen := map[string]bool{}
	prev := ""
	for _, s := range Steps() {
		if s.Section == prev {
			continue
		}
		if seen[s.Section] {
			t.Errorf("section %q resumes after %q; sections must be contiguous", s.Section, prev)
		}
		seen[s.Section] = true
		prev = s.Section
	}
}

// TestFilterCapabilities covers both ends: everything available yields the
// whole catalog, nothing available yields exactly the unconditional steps.
func TestFilterCapabilities(t *testing.T) {
	all, err := Filter(Available{Duplex: true, Soundbank: true, Midi: true, Groups: true})
	if err != nil {
		t.Fatalf("Filter with all capabilities: %v", err)
	}
	if len(all) != len(Steps()) {
		t.Errorf("Filter with all capabilities returned %d steps, want the full catalog of %d",
			len(all), len(Steps()))
	}

	none, err := Filter(Available{})
	if err != nil {
		t.Fatalf("Filter with no capabilities: %v", err)
	}
	for _, s := range none {
		if s.Needs != "" {
			t.Errorf("step %q needs %q but survived an empty Available", s.Title, s.Needs)
		}
	}

	want := 0
	for _, s := range Steps() {
		if s.Needs == "" {
			want++
		}
	}
	if len(none) != want {
		t.Errorf("Filter with no capabilities returned %d steps, want %d", len(none), want)
	}
}

// TestFilterRejectsUnknownCapability guards the authoring vocabulary: a typo in
// Needs must surface as an error, not as a step that silently never shows.
func TestFilterRejectsUnknownCapability(t *testing.T) {
	saved := builtin
	defer func() { builtin = saved }()

	builtin = []Step{{Section: "Welcome", Title: "typo", Body: "x", Needs: "duplexx"}}
	if _, err := Filter(Available{Duplex: true}); err == nil {
		t.Fatal("Filter accepted an unknown capability name")
	}
}

// TestChannelSelectorsTargetChannelOne keeps the strip walk on one strip. The
// tour says "every channel is identical, so we walk this one"; a selector that
// wandered to another strip would make the spotlight jump sideways mid-section
// for no reason the reader can see.
func TestChannelSelectorsTargetChannelOne(t *testing.T) {
	for _, s := range Steps() {
		if s.Section != "Channel strip" || !strings.HasPrefix(s.Target, ".strip[") {
			continue
		}
		// The SoundFont step is the deliberate exception: it points at the
		// channel main.go installs a sampled instrument on.
		if s.Needs == NeedsSoundbank {
			continue
		}
		if !strings.HasPrefix(s.Target, `.strip[data-strip="1"]`) {
			t.Errorf("step %q targets %q; strip-walk steps should stay on channel 1", s.Title, s.Target)
		}
	}
}

// originalSections are the sections of catalog version 1, the tour as it
// stood while tour.seen was a "0"/"1" flag. Readers who finished it have "1"
// stored, so every step outside these sections must carry Since >= 2 or those
// readers will never be shown it (N-027). Rename a section here only together
// with the catalog; adding a section never touches this list.
var originalSections = map[string]bool{
	"Welcome": true, "Transport": true, "Channel strip": true, "Buses": true,
	"Piano": true, "Lessons": true, "Next": true,
}

// TestNewSectionsAreTagged is the tripwire for the authoring step a what's-new
// run depends on: a section added without Since defaults to version 1, which
// every returning reader has already "seen", so it would silently never open
// for them. It also keeps Since in range: never negative, never past Version.
func TestNewSectionsAreTagged(t *testing.T) {
	v := Version()
	for _, s := range Steps() {
		if s.Since < 0 || s.Since > v {
			t.Errorf("step %q: Since %d outside 0..%d", s.Title, s.Since, v)
		}
		if !originalSections[s.Section] && s.Introduced() < 2 {
			t.Errorf("step %q: section %q is not in the original tour, so its steps need Since >= 2",
				s.Title, s.Section)
		}
	}
}

// TestVersion pins how the catalog version is derived: the newest step wins,
// and untagged steps count as the original tour, so an all-original catalog
// is version 1 rather than 0 (0 is reserved in tour.seen for "never opened").
func TestVersion(t *testing.T) {
	cases := []struct {
		name  string
		since []int
		want  int
	}{
		{"empty catalog", nil, 1},
		{"original tour only", []int{0, 0, 0}, 1},
		{"explicit 1 is the original", []int{0, 1}, 1},
		{"one later section", []int{0, 0, 2, 2}, 2},
		{"newest wins regardless of order", []int{3, 0, 2}, 3},
	}
	for _, tc := range cases {
		steps := make([]Step, len(tc.since))
		for i, n := range tc.since {
			steps[i] = Step{Since: n}
		}
		if got := version(steps); got != tc.want {
			t.Errorf("%s: version = %d, want %d", tc.name, got, tc.want)
		}
	}

	// Version reads the live catalog.
	saved := builtin
	defer func() { builtin = saved }()
	builtin = append(append([]Step{}, saved...), Step{Section: "Later", Title: "t", Body: "b", Since: 2})
	if got := Version(); got != 2 {
		t.Errorf("Version with a Since-2 step appended = %d, want 2", got)
	}
}
