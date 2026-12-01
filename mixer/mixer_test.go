package mixer

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/rohanthewiz/go-daw/audio/source"
	"github.com/rohanthewiz/go-daw/module"
)

const (
	testRate  = 48000.0
	testBlock = 256
)

// poisonSource emits finite DC until poisoned, then NaN — standing in for a
// misbehaving plugin or a corrupt float WAV. Switching it back to clean
// models the user fixing the cause (removing the plugin, swapping the file).
type poisonSource struct {
	poisoned bool
	level    float32
}

func (p *poisonSource) Read(l, r []float32) int {
	v := p.level
	if p.poisoned {
		v = float32(math.NaN())
	}
	for i := range l {
		l[i], r[i] = v, v
	}
	return len(l)
}

func (p *poisonSource) Name() string { return "poison" }

func allFinite(buf []float32) bool {
	for _, s := range buf {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			return false
		}
	}
	return true
}

func allZero(buf []float32) bool {
	for _, s := range buf {
		if s != 0 {
			return false
		}
	}
	return true
}

// TestChannelContainsNonFiniteFault drives NaN through a strip with every
// recursive processor engaged and checks the three promises of the fault
// path: the bad block leaves the strip silent (not NaN), the fault is
// counted, and once the source is clean again the strip recovers instead of
// staying latched on NaN state.
func TestChannelContainsNonFiniteFault(t *testing.T) {
	ch := NewChannel(1, testRate, testBlock)
	for _, p := range []string{"hpf.enabled", "lpf.enabled", "comp.enabled", "reverb.enabled"} {
		if err := ch.ApplyParam(p, 1); err != nil {
			t.Fatal(err)
		}
	}
	src := &poisonSource{level: 0.25}
	ch.SetSource(src)

	l, _ := ch.ProcessBlock(testBlock)
	if !allFinite(l) || ch.Faults() != 0 {
		t.Fatalf("clean block: finite=%v faults=%d", allFinite(l), ch.Faults())
	}

	src.poisoned = true
	l, r := ch.ProcessBlock(testBlock)
	if !allZero(l) || !allZero(r) {
		t.Fatal("faulted block should be silenced, got non-zero (NaN?) samples")
	}
	if ch.Faults() != 1 {
		t.Fatalf("faults = %d, want 1", ch.Faults())
	}
	pl, rl, pr, rr := ch.Meter.Levels()
	for _, v := range []float32{pl, rl, pr, rr} {
		if v != v {
			t.Fatal("NaN reached the meter; the SSE frame would fail to encode")
		}
	}

	// Recovery: without the resets, biquad/comp/reverb state would hold NaN
	// and every later block would fault too.
	src.poisoned = false
	before := ch.Faults()
	for range 20 {
		l, _ = ch.ProcessBlock(testBlock)
	}
	if ch.Faults() != before {
		t.Fatalf("strip kept faulting after the source recovered (%d → %d)", before, ch.Faults())
	}
	if !allFinite(l) || allZero(l) {
		t.Fatal("strip did not return to audible, finite output after recovery")
	}
}

// TestApplyParamRejectsNonFinite: clampF lets NaN through (comparisons with
// NaN are false), so ApplyParam must refuse it before it reaches a cell.
func TestApplyParamRejectsNonFinite(t *testing.T) {
	ch := NewChannel(1, testRate, testBlock)
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := ch.ApplyParam("gain", v); err == nil {
			t.Fatalf("ApplyParam(gain, %v) accepted a non-finite value", v)
		}
	}
	if g := ch.GainDB.Get(); g != 0 {
		t.Fatalf("gain changed to %v after rejected writes", g)
	}
}

// TestMuteRampsInsteadOfCutting pins the click-free mute: the block in which
// mute engages fades from the running level to ~0, the next block is
// silent, and unmuting fades back up rather than jumping.
func TestMuteRampsInsteadOfCutting(t *testing.T) {
	ch := NewChannel(1, testRate, testBlock)
	ch.SetSource(&poisonSource{level: 0.5}) // clean DC: easy to read ramps off
	ch.ProcessBlock(testBlock)              // settle the gain/pan ramps

	ch.Mute.Store(true)
	l, _ := ch.ProcessBlock(testBlock)
	first, last := l[0], l[testBlock-1]
	if first < 0.3 {
		t.Fatalf("mute cut instead of ramping: first sample %v, want near the unmuted level", first)
	}
	if last > 1e-6 {
		t.Fatalf("mute ramp should end at 0, got %v", last)
	}
	for i := 1; i < testBlock; i++ {
		if l[i] > l[i-1]+1e-7 {
			t.Fatalf("mute ramp not monotonic at %d: %v → %v", i, l[i-1], l[i])
		}
	}

	l, _ = ch.ProcessBlock(testBlock)
	if !allZero(l) {
		t.Fatal("block after the mute ramp should be silent")
	}

	ch.Mute.Store(false)
	l, _ = ch.ProcessBlock(testBlock)
	if l[0] > 0.01 || l[testBlock-1] < 0.3 {
		t.Fatalf("unmute should ramp up from 0: first %v last %v", l[0], l[testBlock-1])
	}
}

// TestGroupMuteRamps: same promise on the bus, where mute folds into the
// gain ramp.
func TestGroupMuteRamps(t *testing.T) {
	g := NewGroup(1, testBlock)
	fill := func() {
		for i := range testBlock {
			g.L[i], g.R[i] = 0.5, 0.5
		}
	}
	fill()
	g.ProcessBlock(testBlock)

	g.Mute.Store(true)
	fill()
	g.ProcessBlock(testBlock)
	if g.L[0] < 0.4 || g.L[testBlock-1] > 1e-6 {
		t.Fatalf("group mute should ramp 0.5→0: first %v last %v", g.L[0], g.L[testBlock-1])
	}
	fill()
	g.ProcessBlock(testBlock)
	if !allZero(g.L[:testBlock]) {
		t.Fatal("group block after the mute ramp should be silent")
	}
}

// TestApplySceneClampsStripValues: a scene is stored (and hand-editable)
// JSON. Values that are destructive rather than merely odd — ratio 0 makes
// the compressor's slope 1/0 — must be clamped on the way in, exactly as a
// live slider move would be.
func TestApplySceneClampsStripValues(t *testing.T) {
	con := NewConsole(1, 1, testRate, testBlock)
	scene := con.Snapshot()
	cs := &scene.Channels[0]
	cs.GainDB = 1000
	cs.Comp.Enabled = true
	cs.Comp.Ratio = 0
	cs.EQ[0].Enabled = true
	cs.EQ[0].Q = 0
	cs.EQ[0].GainDB = -500
	cs.Reverb.Mix = 7
	cs.Source = SourceState{Type: "osc", FreqHz: 440, LevelDB: -6}
	scene.Master.GainDB = 99
	scene.Groups[0].GainDB = -1e9

	if err := con.ApplyScene(scene); err != nil {
		t.Fatal(err)
	}
	ch := con.Channels[0]
	checks := []struct {
		name      string
		got, want float64
	}{
		{"gain", ch.GainDB.Get(), 12},
		{"comp.ratio", ch.Comp.Ratio.Get(), 1},
		{"eq1.q", ch.EQ[0].Q.Get(), 0.1},
		{"eq1.gain", ch.EQ[0].GainDB.Get(), -18},
		{"reverb.mix", ch.Reverb.Mix.Get(), 1},
		{"master gain", con.Master.GainDB.Get(), 12},
		{"group gain", con.Groups[0].GainDB.Get(), -60},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, want clamped %v", c.name, c.got, c.want)
		}
	}
	if !ch.Comp.Enabled.Load() || !ch.EQ[0].Enabled.Load() {
		t.Error("toggles were not restored through ApplyParam")
	}

	for range 10 {
		l, _ := ch.ProcessBlock(testBlock)
		if !allFinite(l) {
			t.Fatal("clamped scene still produced non-finite audio")
		}
	}
	if ch.Faults() != 0 {
		t.Fatalf("clamped scene faulted %d blocks", ch.Faults())
	}
}

// TestSceneRoundTrip: Snapshot → ApplyScene on a fresh console reproduces
// the strip, now that recall goes through ApplyParam instead of direct Sets.
func TestSceneRoundTrip(t *testing.T) {
	a := NewConsole(2, 1, testRate, testBlock)
	ch := a.Channels[1]
	for name, v := range map[string]float64{
		"gain": -7, "pan": 0.3, "gate.enabled": 1, "gate.threshold": -40,
		"hpf.enabled": 1, "hpf.freq": 120, "eq2.gain": 4.5, "eq2.q": 2,
		"comp.enabled": 1, "comp.ratio": 6, "reverb.enabled": 1, "reverb.decay": 0.8,
	} {
		if err := ch.ApplyParam(name, v); err != nil {
			t.Fatal(name, err)
		}
	}
	ch.GroupIdx.Store(1)

	want := a.Snapshot()
	b := NewConsole(2, 1, testRate, testBlock)
	if err := b.ApplyScene(want); err != nil {
		t.Fatal(err)
	}
	got := b.Snapshot()
	if got.Channels[1].GainDB != -7 || got.Channels[1].Pan != 0.3 || got.Channels[1].Group != 1 ||
		got.Channels[1].Gate != want.Channels[1].Gate || got.Channels[1].HPF != want.Channels[1].HPF ||
		got.Channels[1].EQ != want.Channels[1].EQ || got.Channels[1].Comp != want.Channels[1].Comp ||
		got.Channels[1].Reverb != want.Channels[1].Reverb {
		t.Fatalf("round trip mismatch:\n got  %+v\n want %+v", got.Channels[1], want.Channels[1])
	}
}

// TestSceneRoundTripSynthPreset: the synth's timbre preset survives
// Snapshot → ApplyScene, an old scene with no preset field recalls as piano,
// and an index this build doesn't know degrades to piano instead of leaving
// the channel silent.
func TestSceneRoundTripSynthPreset(t *testing.T) {
	names := source.SynthPresetNames()
	organ := -1
	for i, n := range names {
		if n == "organ" {
			organ = i
		}
	}
	if organ <= 0 {
		t.Fatal("test needs a non-default \"organ\" preset")
	}

	a := NewConsole(2, 1, testRate, testBlock)
	if err := a.SetChannelSource(a.Channels[0], SourceState{Type: "synth", Preset: organ}); err != nil {
		t.Fatal(err)
	}
	want := a.Snapshot()
	if want.Channels[0].Source.Preset != organ {
		t.Fatalf("snapshot preset %d, want %d", want.Channels[0].Source.Preset, organ)
	}

	b := NewConsole(2, 1, testRate, testBlock)
	if err := b.ApplyScene(want); err != nil {
		t.Fatal(err)
	}
	if got := b.Snapshot().Channels[0].Source.Preset; got != organ {
		t.Fatalf("recalled preset %d, want %d", got, organ)
	}

	for _, tc := range []struct {
		name   string
		preset int
	}{{"pre-preset scene", 0}, {"unknown index", len(names) + 5}} {
		c := NewConsole(2, 1, testRate, testBlock)
		if err := c.SetChannelSource(c.Channels[0], SourceState{Type: "synth", Preset: tc.preset}); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		ps, isSynth := c.Channels[0].Source().(*source.PolySynth)
		if !isSynth || ps.Preset() != 0 {
			t.Fatalf("%s: want a synth on piano (0), got %T", tc.name, c.Channels[0].Source())
		}
	}
}

// Compile-time check that the test double satisfies the real interface.
var _ source.Source = (*poisonSource)(nil)

// fakeModule is a scriptable insert: it can panic on demand and records
// the last value each parameter was set to.
type fakeModule struct {
	panics bool
	calls  int
	params map[string]float64
}

func (f *fakeModule) Name() string                  { return "fake" }
func (f *fakeModule) Init(float64, int) error       { f.params = map[string]float64{}; return nil }
func (f *fakeModule) GetParam(id string) float64    { return f.params[id] }
func (f *fakeModule) SetParam(id string, v float64) { f.params[id] = v }
func (f *fakeModule) Params() []module.ParamSpec {
	return []module.ParamSpec{{ID: "depth", Min: 0, Max: 1, Default: 0.5}}
}
func (f *fakeModule) Process(l, r []float32) {
	f.calls++
	if f.panics {
		var m map[string]int
		m["boom"]++ // nil-map write: a realistic plugin bug
	}
	for i := range l {
		l[i] *= 0.5
		r[i] *= 0.5
	}
}

// TestPanickingInsertIsBypassed: a plugin panic on the audio thread used to
// take down the whole process. Now the block is silenced, the module is
// bypassed for the rest of this chain's life, the fault is counted, and the
// insert after it keeps running.
func TestPanickingInsertIsBypassed(t *testing.T) {
	ch := NewChannel(1, testRate, testBlock)
	ch.SetSource(&poisonSource{level: 0.5})
	bad, good := &fakeModule{panics: true}, &fakeModule{}
	bad.Init(testRate, testBlock)
	good.Init(testRate, testBlock)
	ch.SetModules([]module.AudioModule{bad, good})

	l, _ := ch.ProcessBlock(testBlock) // must not panic
	if !allZero(l) {
		t.Fatal("block with a panicking insert should be silenced")
	}
	if ch.Faults() != 1 || len(ch.FailedModules()) != 1 || ch.FailedModules()[0] != 0 {
		t.Fatalf("faults=%d failed=%v, want 1 and [0]", ch.Faults(), ch.FailedModules())
	}

	for range 3 {
		l, _ = ch.ProcessBlock(testBlock)
	}
	if bad.calls != 1 {
		t.Fatalf("bypassed module was called %d times, want 1", bad.calls)
	}
	if good.calls != 4 || allZero(l) {
		t.Fatalf("downstream insert stopped running (calls=%d)", good.calls)
	}

	// Replacing the chain gives a clean slate (the mask lives on the chain).
	ch.SetModules([]module.AudioModule{good})
	if len(ch.FailedModules()) != 0 {
		t.Fatal("failed mask should reset with a new chain")
	}
}

// TestConcurrentAddModuleLosesNothing: copy-on-write with a plain Store let
// two overlapping adds each copy the same old chain, dropping one module.
// Run with -race.
func TestConcurrentAddModuleLosesNothing(t *testing.T) {
	ch := NewChannel(1, testRate, testBlock)
	const n = 50
	done := make(chan struct{})
	for range n {
		go func() {
			ch.AddModule(&fakeModule{})
			done <- struct{}{}
		}()
	}
	for range n {
		<-done
	}
	if got := len(ch.Modules()); got != n {
		t.Fatalf("chain has %d modules after %d concurrent adds", got, n)
	}
}

// TestSetModuleParamClampsToSpec: module params are clamped to the module's
// declared range and unknown IDs are refused, so no request can hand a
// plugin a value that hangs or poisons the audio thread.
func TestSetModuleParamClampsToSpec(t *testing.T) {
	m := &fakeModule{}
	m.Init(testRate, testBlock)
	for _, c := range []struct{ in, want float64 }{{1e20, 1}, {-5, 0}, {0.25, 0.25}} {
		if err := SetModuleParam(m, "depth", c.in); err != nil {
			t.Fatal(err)
		}
		if got := m.GetParam("depth"); got != c.want {
			t.Fatalf("SetModuleParam(%v) stored %v, want %v", c.in, got, c.want)
		}
	}
	if err := SetModuleParam(m, "nope", 1); err == nil {
		t.Fatal("unknown parameter accepted")
	}
	if err := SetModuleParam(m, "depth", math.NaN()); err == nil {
		t.Fatal("NaN accepted")
	}
}

// linkedPos is the package-level param every linkedFake instance shares,
// the way cross_fader's position lives in its .so.
var linkedPos float64

// linkedFake has one shared param ("pos", default 0) and one of its own
// ("side", default 0.25, which the constructor deliberately does not set).
type linkedFake struct{ side float64 }

func (f *linkedFake) Name() string            { return "linked_fake" }
func (f *linkedFake) Init(float64, int) error { return nil }
func (f *linkedFake) Process(l, r []float32)  {}
func (f *linkedFake) GetParam(id string) float64 {
	if id == "pos" {
		return linkedPos
	}
	return f.side
}
func (f *linkedFake) SetParam(id string, v float64) {
	if id == "pos" {
		linkedPos = v
	} else {
		f.side = v
	}
}
func (f *linkedFake) Params() []module.ParamSpec {
	return []module.ParamSpec{
		{ID: "pos", Min: 0, Max: 1, Default: 0},
		{ID: "side", Min: 0, Max: 1, Default: 0.25},
	}
}

// TestSetModuleDefaultsKeepsSharedParams (N-053): adding a second instance
// of a module type with a shared param must not reset it, while its own
// params still get their defaults. The first instance gets every default.
func TestSetModuleDefaultsKeepsSharedParams(t *testing.T) {
	linkedPos = 0.9 // left over from an instance removed earlier
	c := NewConsole(2, 0, testRate, testBlock)

	first := &linkedFake{}
	c.SetModuleDefaults(first)
	if linkedPos != 0 || first.side != 0.25 {
		t.Fatalf("first instance: pos=%v side=%v, want every default (0, 0.25)", linkedPos, first.side)
	}
	c.Channels[0].AddModule(first)

	// Mid-fade: the shared position is at 0.7, the first instance on side B.
	first.SetParam("pos", 0.7)
	first.SetParam("side", 1)

	second := &linkedFake{}
	c.SetModuleDefaults(second)
	if linkedPos != 0.7 {
		t.Errorf("shared pos = %v after adding a second instance, want 0.7 (undisturbed)", linkedPos)
	}
	if second.side != 0.25 {
		t.Errorf("second instance side = %v, want its default 0.25", second.side)
	}
	if first.side != 1 {
		t.Errorf("first instance side = %v, want 1 (untouched)", first.side)
	}

	// A module type nobody else uses still gets all its defaults.
	other := &fakeModule{}
	other.Init(testRate, testBlock)
	c.SetModuleDefaults(other)
	if other.params["depth"] != 0.5 {
		t.Errorf("unshared module depth = %v, want default 0.5", other.params["depth"])
	}
}

// TestModuleIDsSurviveChainEdits (N-043): an insert keeps its instance ID
// while others are added and removed around it, so a request naming it
// reaches it at its new position; an ID that no longer names an insert is
// refused with ErrModuleGone instead of hitting whatever took its slot; and
// a replaced chain (scene recall) gets fresh IDs.
func TestModuleIDsSurviveChainEdits(t *testing.T) {
	ch := NewChannel(1, testRate, testBlock)
	a, b, c := &fakeModule{}, &fakeModule{}, &fakeModule{}
	ida, idb, idc := ch.AddModule(a), ch.AddModule(b), ch.AddModule(c)
	if ida == 0 || ida == idb || idb == idc || ida == idc {
		t.Fatalf("ids not distinct and nonzero: %d %d %d", ida, idb, idc)
	}

	// Another tab removes a: b and c shift down one slot.
	if err := ch.RemoveModuleID(ida); err != nil {
		t.Fatal(err)
	}
	if m, i, err := ch.ModuleByID(idc); err != nil || m != c || i != 1 {
		t.Fatalf("ModuleByID(c) = %v,%d,%v; want c at 1", m, i, err)
	}
	// A stale page still naming a: refused, nothing else removed.
	if err := ch.RemoveModuleID(ida); !errors.Is(err, ErrModuleGone) {
		t.Fatalf("removing a gone id: err=%v, want ErrModuleGone", err)
	}
	if _, _, err := ch.ModuleByID(ida); !errors.Is(err, ErrModuleGone) {
		t.Fatalf("ModuleByID(gone) err=%v, want ErrModuleGone", err)
	}
	mods, ids := ch.ModulesWithIDs()
	if len(mods) != 2 || mods[0] != b || ids[0] != idb || mods[1] != c || ids[1] != idc {
		t.Fatalf("chain after edits: %v %v", mods, ids)
	}

	// Index-based removal keeps ids parallel too.
	if err := ch.RemoveModule(0); err != nil {
		t.Fatal(err)
	}
	if mods, ids = ch.ModulesWithIDs(); len(mods) != 1 || mods[0] != c || ids[0] != idc {
		t.Fatalf("after RemoveModule(0): %v %v", mods, ids)
	}

	// Recall replaces the chain: same module object, new identity.
	ch.SetModules([]module.AudioModule{c})
	if _, ids = ch.ModulesWithIDs(); ids[0] == idc || ids[0] == 0 {
		t.Fatalf("SetModules kept id %d, want a fresh one", ids[0])
	}
	if _, _, err := ch.ModuleByID(idc); !errors.Is(err, ErrModuleGone) {
		t.Fatal("an id from the replaced chain still resolves")
	}
}

// TestConcurrentAddModuleIDsUnique: the CAS retry in AddModule must keep
// the ID it drew, so concurrent adds end with one distinct ID per module.
// Run with -race.
func TestConcurrentAddModuleIDsUnique(t *testing.T) {
	ch := NewChannel(1, testRate, testBlock)
	const n = 50
	got := make(chan uint64, n)
	for range n {
		go func() { got <- ch.AddModule(&fakeModule{}) }()
	}
	returned := map[uint64]bool{}
	for range n {
		returned[<-got] = true
	}
	mods, ids := ch.ModulesWithIDs()
	if len(mods) != n || len(ids) != n || len(returned) != n {
		t.Fatalf("mods=%d ids=%d distinct returned=%d, want %d each", len(mods), len(ids), len(returned), n)
	}
	for _, id := range ids {
		if !returned[id] {
			t.Fatalf("chain id %d was never returned by AddModule", id)
		}
	}
}

// TestSceneRoundTripZeroDBLevel (N-047): a source level of exactly 0 dBFS
// (the slider's top, and where clamping lands any +dB value) must recall
// as 0, not as the type's default. omitempty drops a 0 LevelDB from the
// JSON, so this goes through a real encode/decode. Scenes saved before
// LevelSet existed, and callers that only pass LevelDB, keep their meaning.
func TestSceneRoundTripZeroDBLevel(t *testing.T) {
	src := NewConsole(2, 0, testRate, testBlock)
	if err := src.SetChannelSource(src.Channels[0], SourceState{Type: "osc", FreqHz: 440, LevelDB: -30}); err != nil {
		t.Fatal(err)
	}
	if err := src.SetChannelSource(src.Channels[1], SourceState{Type: "synth"}); err != nil {
		t.Fatal(err)
	}
	src.Channels[0].Source().(*source.Oscillator).LevelDB.Set(0)
	src.Channels[1].Source().(*source.PolySynth).LevelDB.Set(0)

	blob, err := json.Marshal(src.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var scene SceneState
	if err := json.Unmarshal(blob, &scene); err != nil {
		t.Fatal(err)
	}
	dst := NewConsole(2, 0, testRate, testBlock)
	if err := dst.ApplyScene(scene); err != nil {
		t.Fatal(err)
	}
	if got := dst.Channels[0].Source().(*source.Oscillator).LevelDB.Get(); got != 0 {
		t.Errorf("osc level recalled as %v, want 0", got)
	}
	if got := dst.Channels[1].Source().(*source.PolySynth).LevelDB.Get(); got != 0 {
		t.Errorf("synth level recalled as %v, want 0", got)
	}

	// No level at all (an old scene, or a source swap from the UI): defaults.
	for _, c := range []struct {
		ss   SourceState
		want float64
	}{
		{SourceState{Type: "osc"}, -18},
		{SourceState{Type: "synth"}, -12},
		{SourceState{Type: "osc", LevelDB: -24}, -24},   // LevelDB alone still counts
		{SourceState{Type: "synth", LevelDB: 6}, 0},     // clamped to the slider top
		{SourceState{Type: "synth", LevelSet: true}, 0}, // explicit 0 dBFS
	} {
		if err := dst.SetChannelSource(dst.Channels[0], c.ss); err != nil {
			t.Fatal(err)
		}
		var got float64
		switch s := dst.Channels[0].Source().(type) {
		case *source.Oscillator:
			got = s.LevelDB.Get()
		case *source.PolySynth:
			got = s.LevelDB.Get()
		}
		if got != c.want {
			t.Errorf("%+v: level %v, want %v", c.ss, got, c.want)
		}
	}
}

// TestMeterCountsClips (N-029): a block that reaches full scale counts
// once (on either side), quieter blocks and the decaying peak of an old
// over don't count, so a reader latching on growth sees exactly the overs.
func TestMeterCountsClips(t *testing.T) {
	var m Meter
	quiet := make([]float32, 256)
	loud := make([]float32, 256)
	for i := range quiet {
		quiet[i] = 0.5
	}
	copy(loud, quiet)
	loud[100] = -1.2 // one over, on the left only

	m.StoreBlock(quiet, quiet)
	if m.Clips() != 0 {
		t.Fatalf("clips = %d after a -6 dB block", m.Clips())
	}
	m.StoreBlock(loud, quiet)
	if m.Clips() != 1 {
		t.Fatalf("clips = %d after one over, want 1", m.Clips())
	}
	for range 5 { // the published peak decays from 1.2; that is not a new over
		m.StoreBlock(quiet, quiet)
	}
	if m.Clips() != 1 {
		t.Fatalf("clips = %d after quiet blocks, want still 1", m.Clips())
	}
	m.StoreBlock(quiet, loud)
	if m.Clips() != 2 {
		t.Fatalf("clips = %d after an over on the right, want 2", m.Clips())
	}
}

// TestSceneRoundTripBankFX (N-015): a SoundFont channel with its bank
// reverb/chorus off recalls off; the default (on) leaves no trace in the
// scene, so older scenes recall as they always did.
func TestSceneRoundTripBankFX(t *testing.T) {
	const bank = "../soundbanks/GeneralUser-GS.sf2"
	if _, err := os.Stat(bank); err != nil {
		t.Skipf("no test bank at %s", bank)
	}
	src := NewConsole(2, 0, testRate, testBlock)
	for _, ch := range src.Channels {
		if err := src.SetChannelSource(ch, SourceState{Type: "sfont", Path: bank}); err != nil {
			t.Fatal(err)
		}
	}
	src.Channels[0].Source().(*source.SFSynth).SetFX(false)
	blob, err := json.Marshal(src.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(blob), `"fxOff":true`); n != 1 {
		t.Fatalf("scene has %d fxOff entries, want 1 (only the channel switched off)", n)
	}
	var scene SceneState
	if err := json.Unmarshal(blob, &scene); err != nil {
		t.Fatal(err)
	}
	dst := NewConsole(2, 0, testRate, testBlock)
	if err := dst.ApplyScene(scene); err != nil {
		t.Fatal(err)
	}
	if dst.Channels[0].Source().(*source.SFSynth).FX() || !dst.Channels[1].Source().(*source.SFSynth).FX() {
		t.Fatal("recalled FX states differ from the saved ones")
	}
}

// TestSceneSolo (N-033): solo is saved and recalled per channel, and a
// scene with nothing soloed carries no solo key at all (omitempty), so
// scenes from before solo existed and solo-free ones encode the same way.
func TestSceneSolo(t *testing.T) {
	src := NewConsole(3, 0, testRate, testBlock)
	blob, _ := json.Marshal(src.Snapshot())
	if strings.Contains(string(blob), `"solo"`) {
		t.Fatal("a scene with nothing soloed mentions solo")
	}
	src.Channels[1].Solo.Store(true)
	blob, _ = json.Marshal(src.Snapshot())
	var scene SceneState
	if err := json.Unmarshal(blob, &scene); err != nil {
		t.Fatal(err)
	}
	dst := NewConsole(3, 0, testRate, testBlock)
	dst.Channels[0].Solo.Store(true) // a solo the scene doesn't have is cleared
	if err := dst.ApplyScene(scene); err != nil {
		t.Fatal(err)
	}
	if dst.Channels[0].Solo.Load() || !dst.Channels[1].Solo.Load() || dst.Channels[2].Solo.Load() {
		t.Fatal("recalled solos differ from the saved ones")
	}
	if !dst.AnySolo() {
		t.Fatal("AnySolo false with channel 2 soloed")
	}
}
