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

// TestWavSelect (N-039): the WAV source is picked from a select over the
// samples and recordings folders (no free-text path box), labelled by
// folder and file, and the wav option is disabled when neither folder holds
// a WAV, like sfont without banks.
func TestWavSelect(t *testing.T) {
	ch := mixer.NewChannel(2, 48000, 256)
	render := func(files []string) string {
		b := element.NewBuilder()
		ChannelStrip{Ch: ch, WavFiles: files}.Render(b)
		return b.String()
	}

	html := render([]string{"samples/kick.wav", "recordings/bounce-1.wav"})
	if strings.Contains(html, `data-role="wav-path"`) || strings.Contains(html, `data-role="wav-load"`) {
		t.Fatal("free-text WAV path box is still rendered")
	}
	if !strings.Contains(html, `data-role="wav-file" data-id="2"`) {
		t.Fatalf("no wav-file select for channel 2 in:\n%s", html)
	}
	for _, opt := range []string{
		`<option value="samples/kick.wav">samples/kick.wav</option>`,
		`<option value="recordings/bounce-1.wav">recordings/bounce-1.wav</option>`,
	} {
		if !strings.Contains(html, opt) {
			t.Fatalf("missing %s", opt)
		}
	}
	if strings.Contains(html, `<option value="wav" disabled="disabled">`) {
		t.Fatal("wav option disabled although WAVs exist")
	}

	if html := render(nil); !strings.Contains(html, `<option value="wav" disabled="disabled">`) {
		t.Fatal("wav option enabled with no WAVs to pick")
	}
}

// TestWavOptions: the playing WAV stays listed (and so selectable as
// current) after its file leaves the folder; otherwise the list is the scan.
func TestWavOptions(t *testing.T) {
	files := []string{"samples/a.wav", "samples/b.wav"}
	if got := wavOptions(files, "samples/b.wav"); len(got) != 2 {
		t.Fatalf("current in list: got %q", got)
	}
	if got := wavOptions(files, ""); len(got) != 2 {
		t.Fatalf("no current: got %q", got)
	}
	got := wavOptions(files, "samples/gone.wav")
	if len(got) != 3 || got[0] != "samples/gone.wav" {
		t.Fatalf("current missing from scan: got %q, want it first", got)
	}
	if l := wavLabel("/abs/path/to/samples/kick.wav"); l != "samples/kick.wav" {
		t.Fatalf("wavLabel = %q", l)
	}
}
