package audio

import (
	"math"
	"testing"

	"github.com/rohanthewiz/go-daw/config"
	"github.com/rohanthewiz/go-daw/mixer"
)

// rmsOf returns the RMS of one side of an interleaved block.
func rmsOf(buf []float32, side int) float64 {
	sum := 0.0
	for i := side; i < len(buf); i += 2 {
		sum += float64(buf[i]) * float64(buf[i])
	}
	return math.Sqrt(sum / float64(len(buf)/2))
}

// TestSoloChangesMonitorNotMix (N-033): soloing switches the device output
// to the solo bus (after a one-block crossfade) and back, while the master,
// which feeds the meter and the recorder tap, keeps the full mix
// throughout. The engine is never started; processBlock is driven directly.
func TestSoloChangesMonitorNotMix(t *testing.T) {
	cfg := &config.Config{ChannelCount: 2, SampleRate: 48000, BlockSize: 256}
	e := NewEngine(cfg)
	con := e.Console
	if err := con.SetChannelSource(con.Channels[0], mixer.SourceState{Type: "osc", FreqHz: 220, LevelDB: -12}); err != nil {
		t.Fatal(err)
	}
	// Channel 2 has no source: soloing it should make the monitor silent.

	const n = 256
	out := make([]float32, n*2)
	master := make([]float32, n*2)
	render := func() {
		e.processBlock(out, nil, 0, n)
		for i := 0; i < n; i++ { // what the recorder tap and meters saw
			master[2*i], master[2*i+1] = con.Master.L[i], con.Master.R[i]
		}
	}
	same := func(a, b []float32) bool {
		for i := range a {
			if math.Abs(float64(a[i]-b[i])) > 1e-6 {
				return false
			}
		}
		return true
	}

	for range 4 {
		render()
	}
	if !same(out, master) || rmsOf(out, 0) < 0.05 {
		t.Fatal("with nothing soloed the monitor should be the master")
	}

	con.Channels[1].Solo.Store(true)
	render() // crossfade block
	render()
	if rmsOf(out, 0) > 1e-6 || rmsOf(out, 1) > 1e-6 {
		t.Fatalf("monitor rms %.4g with only a silent channel soloed, want silence", rmsOf(out, 0))
	}
	if rmsOf(master, 0) < 0.05 {
		t.Fatal("soloing changed the master: the recorder would lose channel 1")
	}

	con.Channels[1].Solo.Store(false)
	con.Channels[0].Solo.Store(true)
	render()
	render()
	if !same(out, master) {
		t.Fatal("soloing the only sounding channel should monitor exactly what the master carries (it's under the limiter)")
	}

	con.Channels[0].Solo.Store(false)
	render() // crossfade back
	render()
	if !same(out, master) {
		t.Fatal("after clearing solo the monitor should be the master again")
	}
}

// TestSoloCrossfadeHasNoStep: the block that switches the monitor fades
// between the two signals instead of jumping, so a solo press doesn't click.
func TestSoloCrossfadeHasNoStep(t *testing.T) {
	cfg := &config.Config{ChannelCount: 2, SampleRate: 48000, BlockSize: 256}
	e := NewEngine(cfg)
	con := e.Console
	if err := con.SetChannelSource(con.Channels[0], mixer.SourceState{Type: "osc", FreqHz: 50, LevelDB: -6}); err != nil {
		t.Fatal(err)
	}
	const n = 256
	out := make([]float32, n*2)
	for range 4 {
		e.processBlock(out, nil, 0, n)
	}
	last := out[2*(n-1)]
	con.Channels[1].Solo.Store(true) // silent channel: monitor heads to zero
	e.processBlock(out, nil, 0, n)
	// A 50 Hz tone moves < 0.004 per sample at -6 dB; a hard switch would
	// jump straight from |last| to 0 at the block edge.
	if jump := math.Abs(float64(out[0] - last)); jump > 0.01 {
		t.Fatalf("monitor jumped by %.4f at the solo switch; want a fade", jump)
	}
	if math.Abs(float64(out[2*(n-1)])) > 0.01 {
		t.Fatalf("crossfade didn't reach the solo bus by the block's end: %.4f", out[2*(n-1)])
	}
}

// TestStopRecordingIf (N-013): a lesson take stops only its own recorder.
// Once REC has ended it and a new take started, the lesson's stop must
// leave the new take running; and it reports whether it stopped anything.
func TestStopRecordingIf(t *testing.T) {
	cfg := &config.Config{ChannelCount: 1, SampleRate: 48000, BlockSize: 256, RecordingsDir: t.TempDir()}
	e := NewEngine(cfg)

	lesson, err := e.StartRecordingNamed("lesson-1-first-steps")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.StartRecordingNamed("lesson-1-first-steps"); err == nil {
		t.Fatal("second take started while one records")
	}
	// REC ends the lesson's take, and a REC take starts.
	if _, _, err := e.StopRecording(); err != nil {
		t.Fatal(err)
	}
	other, err := e.StartRecording()
	if err != nil {
		t.Fatal(err)
	}

	if _, _, stopped := e.StopRecordingIf(lesson); stopped {
		t.Fatal("StopRecordingIf stopped a recorder that was no longer the engine's")
	}
	if e.Recorder() != other {
		t.Fatal("the unrelated take was detached")
	}
	path, _, stopped := e.StopRecordingIf(other)
	if !stopped || path != other.Path() || e.Recorder() != nil {
		t.Fatalf("StopRecordingIf(own) = %q, %v; recorder after = %v", path, stopped, e.Recorder())
	}
	if _, _, stopped := e.StopRecordingIf(nil); stopped {
		t.Fatal("StopRecordingIf(nil) reported a stop")
	}
}
