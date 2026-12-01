package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/go-daw/audio/source"
	"github.com/rohanthewiz/go-daw/mixer"
)

// TestSynthPresetSelect: a synth channel renders a preset select listing
// every preset in table order, with the synth's current preset selected, so
// a reload (or a recalled scene) shows the timbre that is actually playing.
func TestSynthPresetSelect(t *testing.T) {
	names := source.SynthPresetNames()
	pick := len(names) - 1 // any non-default slot

	ch := mixer.NewChannel(3, 48000, 256)
	ps := source.NewPolySynth(48000, -12)
	ps.SetPreset(pick)
	ch.SetSource(ps)

	b := element.NewBuilder()
	ChannelStrip{Ch: ch}.Render(b)
	html := b.String()

	if !strings.Contains(html, `data-role="synth-preset" data-id="3"`) {
		t.Fatalf("no synth-preset select for channel 3 in:\n%s", html)
	}
	// Options appear in index order, each value being its table index.
	last := -1
	for i, n := range names {
		opt := `<option value="` + strconv.Itoa(i) + `"`
		at := strings.Index(html, opt)
		if at < 0 || at < last || !strings.Contains(html[at:], ">"+n+"</option>") {
			t.Fatalf("option %d (%s) missing or out of order", i, n)
		}
		last = at
	}
	if !strings.Contains(html, `<option value="`+strconv.Itoa(pick)+`" selected="selected">`+names[pick]+`</option>`) {
		t.Fatalf("current preset %q not selected", names[pick])
	}
}
