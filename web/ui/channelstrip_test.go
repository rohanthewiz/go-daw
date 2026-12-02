package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/go-daw/audio/source"
	"github.com/rohanthewiz/go-daw/mixer"
	"github.com/rohanthewiz/go-daw/module"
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

// famInsert is an insert that declares a module family (N-031); plainInsert
// declares none.
type famInsert struct {
	plainInsert
	fam module.Family
}

func (f famInsert) Family() module.Family { return f.fam }

type plainInsert struct{}

func (plainInsert) Name() string                  { return "plain" }
func (plainInsert) Init(float64, int) error       { return nil }
func (plainInsert) Process(l, r []float32)        {}
func (plainInsert) Params() []module.ParamSpec    { return nil }
func (plainInsert) SetParam(id string, v float64) {}
func (plainInsert) GetParam(id string) float64    { return 0 }

// TestModuleFamilyAttr (N-031): an insert whose module declares a known
// family carries data-fam on its own .mod element, which is what the
// stylesheet keys the colour on; one that declares nothing, or a family the
// stylesheet doesn't map, renders without it and keeps the section's blue.
func TestModuleFamilyAttr(t *testing.T) {
	ch := mixer.NewChannel(1, 48000, 256)
	dyn := ch.AddModule(famInsert{fam: module.FamilyDynamics})
	plain := ch.AddModule(plainInsert{})
	typo := ch.AddModule(famInsert{fam: "dynamic"})

	b := element.NewBuilder()
	ChannelStrip{Ch: ch}.Render(b)
	html := b.String()

	modTag := func(mid uint64) string {
		return `<div class="mod" data-mid="` + strconv.FormatUint(mid, 10) + `"`
	}
	if !strings.Contains(html, modTag(dyn)+` data-fam="dynamics">`) {
		t.Errorf("dynamics insert lacks data-fam on its .mod:\n%s", html)
	}
	for name, mid := range map[string]uint64{"plain": plain, "unknown family": typo} {
		if !strings.Contains(html, modTag(mid)+`>`) {
			t.Errorf("%s insert: want a .mod with no data-fam:\n%s", name, html)
		}
	}
	if n := strings.Count(html, "data-fam="); n != 1 {
		t.Errorf("data-fam appears %d times, want 1", n)
	}
}
