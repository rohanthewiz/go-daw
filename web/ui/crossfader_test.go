package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/rohanthewiz/element"
	"github.com/rohanthewiz/go-daw/mixer"
	"github.com/rohanthewiz/go-daw/module"
)

// fakeXF stands in for the cross_fader plugin: a shared position and a
// per-instance side, under the plugin's registry name.
type fakeXF struct {
	pos  *float64
	side float64
}

func (f *fakeXF) Name() string                  { return crossFaderModule }
func (f *fakeXF) Init(float64, int) error       { return nil }
func (f *fakeXF) Process(l, r []float32)        {}
func (f *fakeXF) Params() []module.ParamSpec    { return nil }
func (f *fakeXF) SetParam(id string, v float64) {}
func (f *fakeXF) GetParam(id string) float64 {
	if id == "position" {
		return *f.pos
	}
	return f.side
}

func renderPanel(con *mixer.Console) string {
	b := element.NewBuilder()
	CrossfaderPanel{Console: con}.Render(b)
	return b.String()
}

// TestCrossfaderPanel (N-026): no panel without a cross_fader; with some, one
// fader addressed to the first instance (by mid) at the shared position,
// and the A/B ends listing channels by their Side.
func TestCrossfaderPanel(t *testing.T) {
	con := mixer.NewConsole(3, 0, 48000, 256)
	if html := renderPanel(con); html != "" {
		t.Fatalf("panel rendered with no cross_fader: %q", html)
	}
	pos := 0.25
	con.Channels[0].SetName("Drums")
	con.Channels[2].SetName("Keys")
	mid1 := con.Channels[0].AddModule(&fakeXF{pos: &pos, side: 0})
	con.Channels[2].AddModule(&fakeXF{pos: &pos, side: 1})
	html := renderPanel(con)
	for _, want := range []string{
		`class="xfader"`, `data-mid="` + strconv.FormatUint(mid1, 10) + `"`, `data-id="1"`, `data-param="position"`,
		`value="0.2500"`, `id="xf-a">Drums<`, `id="xf-b">Keys<`, `25% toward B`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("panel lacks %s:\n%s", want, html)
		}
	}
}
