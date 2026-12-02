package ui

import (
	"strings"
	"testing"

	"github.com/rohanthewiz/element"
)

// TestMetroKeyRendersEngineState (N-021): the metronome runs in the engine
// and survives a reload, so the CLICK key must render lit when it is
// running. Before, the key always rendered off: the clock died with the page.
func TestMetroKeyRendersEngineState(t *testing.T) {
	for _, on := range []bool{false, true} {
		b := element.NewBuilder()
		TransportBar{MetroOn: on, MetroBPM: "96", MetroBeats: "3"}.Render(b)
		html := b.String()

		i := strings.Index(html, `id="metro-btn"`)
		if i < 0 {
			t.Fatal("no CLICK key rendered")
		}
		// The key's own tag: from its opening "<" to its closing ">".
		tag := html[strings.LastIndex(html[:i], "<"):]
		tag = tag[:strings.Index(tag, ">")+1]
		if lit := strings.Contains(tag, `data-on="1"`) && strings.Contains(tag, `aria-pressed="true"`); lit != on {
			t.Errorf("MetroOn=%v rendered %s", on, tag)
		}
		if !strings.Contains(html, `id="metro-bpm"`) || !strings.Contains(html, `value="96"`) {
			t.Error("BPM input lost its value")
		}
		if !strings.Contains(html, `value="3" selected="selected"`) {
			t.Error("3/4 not selected")
		}
	}
}
