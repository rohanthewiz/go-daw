package web

import (
	"regexp"
	"strings"
	"testing"

	"github.com/rohanthewiz/go-daw/module"
	styl "github.com/rohanthewiz/go-styl"
)

// familySection names, for each module family, a strip section that
// already wears that family's colour. A module declaring the family must
// render in exactly that colour: the point of naming families rather than
// colours is that an insert matches the section it behaves like.
var familySection = map[module.Family]string{
	module.FamilyEffects:  `.sect[data-sect="modules"]`,
	module.FamilyDynamics: `.sect[data-sect="comp"]`,
	module.FamilyEQ:       `.sect[data-sect="eq"]`,
	module.FamilyInput:    `.src-row`,
	module.FamilyPan:      `.ctl-pan`,
}

// cssRule matches one innermost "selectors{declarations}" block of the
// compiled (minified) stylesheet. Nested at-rules such as @keyframes yield
// their inner blocks, which never declare --fam, so they are harmless.
var cssRule = regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)

// famFor returns the --fam value the compiled CSS gives to elements that
// match sel exactly as one entry of a rule's selector list. When several
// rules set it, the last wins, as it does in the cascade for selectors of
// equal specificity.
func famFor(css, sel string) (val string, ok bool) {
	for _, m := range cssRule.FindAllStringSubmatch(css, -1) {
		listed := false
		for _, s := range strings.Split(m[1], ",") {
			if strings.TrimSpace(s) == sel {
				listed = true
				break
			}
		}
		if !listed {
			continue
		}
		for _, decl := range strings.Split(m[2], ";") {
			if v, found := strings.CutPrefix(strings.TrimSpace(decl), "--fam:"); found {
				val, ok = strings.TrimSpace(v), true
			}
		}
	}
	return val, ok
}

// TestModuleFamiliesStyled (N-031): every family a module can declare has a
// .mod[data-fam] rule in main.styl, and it sets the same --fam as the
// section it is named after. Catches a family added to module.Families()
// without CSS (the insert would silently stay blue) and a family whose
// insert colour drifts from its section's.
func TestModuleFamiliesStyled(t *testing.T) {
	css, err := styl.Compile(stylSource, styl.Options{})
	if err != nil {
		t.Fatalf("compiling main.styl: %v", err)
	}
	for _, fam := range module.Families() {
		ref, known := familySection[fam]
		if !known {
			t.Errorf("family %q has no reference section in familySection; add the section that shares its colour", fam)
			continue
		}
		want, ok := famFor(css, ref)
		if !ok {
			t.Errorf("family %q: reference section %s sets no --fam", fam, ref)
			continue
		}
		sel := `.mod[data-fam="` + string(fam) + `"]`
		got, ok := famFor(css, sel)
		if !ok {
			t.Errorf("family %q: no %s rule setting --fam in main.styl", fam, sel)
			continue
		}
		if got != want {
			t.Errorf("family %q: %s sets --fam %s, but %s uses %s", fam, sel, got, ref, want)
		}
	}
}
