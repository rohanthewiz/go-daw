package module

import "testing"

// plainMod is a module that declares no family.
type plainMod struct{}

func (plainMod) Name() string                  { return "plain" }
func (plainMod) Init(float64, int) error       { return nil }
func (plainMod) Process(l, r []float32)        {}
func (plainMod) Params() []ParamSpec           { return nil }
func (plainMod) SetParam(id string, v float64) {}
func (plainMod) GetParam(id string) float64    { return 0 }

// famMod declares whatever family it is given.
type famMod struct {
	plainMod
	fam Family
}

func (f famMod) Family() Family { return f.fam }

// TestFamilyOf (N-031): a declared family comes back as declared; no
// declaration, an empty one, an unknown name or a nil module all mean ""
// (inherit the section's colour).
func TestFamilyOf(t *testing.T) {
	for _, f := range Families() {
		if got := FamilyOf(famMod{fam: f}); got != f {
			t.Errorf("FamilyOf(declares %q) = %q", f, got)
		}
	}
	for name, m := range map[string]AudioModule{
		"no FamilyMember": plainMod{},
		"empty family":    famMod{fam: ""},
		"unknown family":  famMod{fam: "reverb"},
		"wrong case":      famMod{fam: "Dynamics"},
		"nil module":      nil,
	} {
		if got := FamilyOf(m); got != "" {
			t.Errorf("%s: FamilyOf = %q, want \"\"", name, got)
		}
	}
}

// TestFamiliesIsACopy: a caller editing the returned slice can't widen (or
// break) the set FamilyOf validates against.
func TestFamiliesIsACopy(t *testing.T) {
	fs := Families()
	fs[0] = "reverb"
	if FamilyOf(famMod{fam: "reverb"}) != "" || Families()[0] != FamilyEffects {
		t.Fatal("editing Families()'s result changed the known set")
	}
}
