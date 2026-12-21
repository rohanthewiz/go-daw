package ui

import (
	"strings"
	"testing"

	"github.com/rohanthewiz/element"
)

// TestTutorialRecRendersPreference (N-013): the lesson-take key renders
// checked from the saved preference, like Count-in, so the lamp never
// flashes the wrong state on load; and the tour's .tut-rec target exists.
func TestTutorialRecRendersPreference(t *testing.T) {
	for _, on := range []bool{false, true} {
		b := element.NewBuilder()
		TutorialPanel{CountIn: true, Rec: on}.Render(b)
		html := b.String()

		i := strings.Index(html, `id="tut-rec"`)
		if i < 0 {
			t.Fatal("no Rec key rendered")
		}
		tag := html[strings.LastIndex(html[:i], "<"):]
		tag = tag[:strings.Index(tag, ">")+1]
		if checked := strings.Contains(tag, `checked="checked"`); checked != on {
			t.Errorf("Rec=%v rendered %s", on, tag)
		}
		if !strings.Contains(html, `class="tut-countin tut-rec"`) {
			t.Error("Rec key lost the lamp style or the tour's .tut-rec target")
		}
	}
}
