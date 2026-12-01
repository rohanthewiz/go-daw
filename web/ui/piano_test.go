package ui

import (
	"math"
	"strings"
	"testing"

	"github.com/rohanthewiz/element"
)

// TestVelCurvesTable pins the invariants app.js relies on when it evaluates
// the rendered curve table: the default (first) entry is linear so a fresh
// browser plays exactly as before curves existed, keys are unique (they are
// localStorage values), and every entry is either a usable exponent or a
// usable constant — never both, never neither.
func TestVelCurvesTable(t *testing.T) {
	if len(velCurves) == 0 {
		t.Fatal("no velocity curves")
	}
	if first := velCurves[0]; first.Gamma != 1 || first.Fixed != 0 {
		t.Errorf("default curve %q = gamma %v fixed %v, want linear (gamma 1, not fixed)",
			first.Key, first.Gamma, first.Fixed)
	}

	seen := map[string]bool{}
	for _, c := range velCurves {
		if c.Key == "" || c.Label == "" {
			t.Errorf("curve %+v: key and label are required", c)
		}
		if seen[c.Key] {
			t.Errorf("duplicate curve key %q", c.Key)
		}
		seen[c.Key] = true

		switch {
		case c.Fixed != 0:
			// A fixed velocity of 0 would read as "no pressure data" on the
			// synths, and above 1 would be clamped anyway.
			if c.Fixed <= 0 || c.Fixed > 1 {
				t.Errorf("curve %q: fixed %v outside (0, 1]", c.Key, c.Fixed)
			}
		case c.Gamma <= 0 || math.IsNaN(c.Gamma) || math.IsInf(c.Gamma, 0):
			// v^0 is a constant 1 and a negative exponent inverts the curve.
			t.Errorf("curve %q: gamma %v must be a positive finite exponent", c.Key, c.Gamma)
		}
	}

	// Soft and hard must bend the right way, or the labels lie.
	for _, c := range velCurves {
		if c.Key == "soft" && !(c.Gamma < 1) {
			t.Errorf("soft gamma %v, want < 1 (lifts light touches)", c.Gamma)
		}
		if c.Key == "hard" && !(c.Gamma > 1) {
			t.Errorf("hard gamma %v, want > 1 (holds back light touches)", c.Gamma)
		}
	}
}

// TestVelCurveAttrs checks the rendered option markup: shapeVel() in app.js
// branches on the presence of data-fixed, so a fixed curve must not also
// carry data-gamma, and a shaped one must not carry data-fixed.
func TestVelCurveAttrs(t *testing.T) {
	b := element.NewBuilder()
	b.Select("id", "vel-curve").R(
		b.Wrap(func() {
			for _, c := range velCurves {
				b.Option(velCurveAttrs(c)...).T(c.Label)
			}
		}),
	)
	html := b.String()

	for _, want := range []string{
		`<option value="linear" data-gamma="1">Vel: linear</option>`,
		`<option value="soft" data-gamma="0.6">Vel: soft</option>`,
		`<option value="hard" data-gamma="1.7">Vel: hard</option>`,
		`<option value="fixed" data-fixed="0.8">Vel: fixed</option>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("rendered select missing %s\n got: %s", want, html)
		}
	}
	nFixed := 0
	for _, c := range velCurves {
		if c.Fixed > 0 {
			nFixed++
		}
	}
	if strings.Count(html, "data-gamma") != len(velCurves)-nFixed || strings.Count(html, "data-fixed") != nFixed {
		t.Errorf("each option should carry exactly one of data-gamma / data-fixed; got: %s", html)
	}
}
