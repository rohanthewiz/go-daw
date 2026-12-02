package web

import (
	"strconv"
	"testing"

	"github.com/rohanthewiz/go-daw/tour"
)

// TestTourSeenSetting (N-027): tour.seen holds a catalog version. Values saved
// while it was a "0"/"1" flag must still validate and read the same, and the
// render side must never hand the client a version it cannot reason about.
func TestTourSeenSetting(t *testing.T) {
	v := tour.Version()
	validate := settingValidators["tour.seen"]

	for _, ok := range []string{"0", "1", strconv.Itoa(v)} {
		if err := validate(ok); err != nil {
			t.Errorf("tour.seen %q rejected: %v", ok, err)
		}
	}
	// Above the running catalog's version means nothing to this build, and
	// the client only ever posts data-version, so refuse rather than store it.
	for _, bad := range []string{"", "-1", "x", "1.5", strconv.Itoa(v + 1)} {
		if err := validate(bad); err == nil {
			t.Errorf("tour.seen %q accepted", bad)
		}
	}

	reads := []struct {
		stored string
		want   int
	}{
		{"0", 0}, // never opened: the full tour opens
		{"1", 1}, // finished the original tour (the old flag's "1")
		{"", 0},  // unreadable counts as never seen, as with the old flag
		{"yes", 0},
		{"-3", 0},
		{strconv.Itoa(v + 5), v}, // a newer build's database: nothing is new here
	}
	for _, r := range reads {
		if got := tourSeen(r.stored); got != r.want {
			t.Errorf("tourSeen(%q) = %d, want %d", r.stored, got, r.want)
		}
	}
}
