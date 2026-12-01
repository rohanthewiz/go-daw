package web

import (
	"strings"
	"testing"

	"github.com/rohanthewiz/go-daw/mixer"
	"github.com/rohanthewiz/go-daw/module"
)

// sharedPos plays cross_fader's package-level position: one value every
// instance of fakeLinked reads and writes.
var sharedPos float64

// fakeLinked has one param shared across instances ("pos") and one of its
// own ("side"), the shape of the cross_fader plugin.
type fakeLinked struct{ side float64 }

func (f *fakeLinked) Name() string            { return "fake_linked" }
func (f *fakeLinked) Init(float64, int) error { return nil }
func (f *fakeLinked) Process(l, r []float32)  {}
func (f *fakeLinked) Params() []module.ParamSpec {
	return []module.ParamSpec{{ID: "pos", Max: 1}, {ID: "side", Max: 1}}
}
func (f *fakeLinked) SetParam(id string, v float64) {
	if id == "pos" {
		sharedPos = v
	} else {
		f.side = v
	}
}
func (f *fakeLinked) GetParam(id string) float64 {
	if id == "pos" {
		return sharedPos
	}
	return f.side
}

// fakeOther shares the param name "pos" but is a different module type, so
// it must never be reported as moved by a fake_linked change.
type fakeOther struct{ fakeLinked }

func (f *fakeOther) Name() string { return "fake_other" }

// TestModuleParamChangesFindsLinkedInstances pins the before/after reading
// that lets a cross_fader position move the slider on every channel: the
// shared param reports every same-type instance, a per-instance param only
// the one that was set, and an unchanged value nothing.
func TestModuleParamChangesFindsLinkedInstances(t *testing.T) {
	sharedPos = 0
	con := mixer.NewConsole(3, 0, 48000, 256)
	a, b := &fakeLinked{}, &fakeLinked{}
	midA := con.Channels[0].AddModule(a)
	con.Channels[1].AddModule(&fakeOther{})
	midB := con.Channels[1].AddModule(b) // index 1 on channel 2
	midC := con.Channels[2].AddModule(&fakeLinked{})

	set := func(m module.AudioModule, id string, v float64) []ctlChange {
		readings := sameTypeParams(con, m.Name(), id)
		m.SetParam(id, v)
		return moduleParamChanges(readings, id)
	}

	got := set(a, "pos", 0.7)
	want := []ctlChange{
		{T: "mod", ID: 1, Idx: 0, Mid: midA, Param: "pos", V: 0.7},
		{T: "mod", ID: 2, Idx: 1, Mid: midB, Param: "pos", V: 0.7},
		{T: "mod", ID: 3, Idx: 0, Mid: midC, Param: "pos", V: 0.7},
	}
	if len(got) != len(want) {
		t.Fatalf("shared param: got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("shared param change %d: got %+v, want %+v", i, got[i], want[i])
		}
	}

	got = set(b, "side", 1)
	if len(got) != 1 || got[0] != (ctlChange{T: "mod", ID: 2, Idx: 1, Mid: midB, Param: "side", V: 1}) {
		t.Errorf("per-instance param: got %+v, want only channel 2's", got)
	}

	if got = set(a, "pos", 0.7); len(got) != 0 {
		t.Errorf("unchanged value: got %+v, want no changes", got)
	}
}

// TestTabIDFilter checks the filter on the X-Tab-Id echo:
// app.js sends lowercase base-36 up to 10 chars; anything else is dropped,
// not relayed to every tab.
func TestTabIDFilter(t *testing.T) {
	cases := map[string]bool{
		"":                                 true, // absent is fine, and stays ""
		"k3j9x0a1qz":                       true,
		"tab":                              true,
		strings.Repeat("a", maxTabIDLen):   true,
		strings.Repeat("a", maxTabIDLen+1): false,
		"ABC":                              false,
		"a b":                              false,
		`"><script>`:                       false,
	}
	for in, keep := range cases {
		got := filterTabID(in)
		if keep && got != in || !keep && got != "" {
			t.Errorf("filterTabID(%q) = %q, keep=%v", in, got, keep)
		}
	}
}
