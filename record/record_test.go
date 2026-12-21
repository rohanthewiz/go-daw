package record

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// wavSizes reads the two header size fields straight off disk — what any
// player sees, whether or not the writer ever closed the file.
func wavSizes(t *testing.T, path string) (riff, data uint32, fileLen int64) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < wavHeaderSize || string(b[0:4]) != "RIFF" || string(b[36:40]) != "data" {
		t.Fatalf("not a WAV header: % x", b[:min(len(b), wavHeaderSize)])
	}
	return binary.LittleEndian.Uint32(b[4:8]), binary.LittleEndian.Uint32(b[40:44]), int64(len(b))
}

func TestRingPushPopAndOverrun(t *testing.T) {
	rb := newF32Ring(8) // already a power of two
	if !rb.Push([]float32{1, 2, 3, 4, 5, 6}) {
		t.Fatal("push into empty ring refused")
	}
	if rb.Push([]float32{7, 8, 9}) {
		t.Fatal("push past capacity accepted (6+3 > 8)")
	}
	if rb.Overruns() != 1 {
		t.Fatalf("overruns = %d, want 1", rb.Overruns())
	}
	out := make([]float32, 4)
	if n, _ := rb.Pop(out); n != 4 || out[0] != 1 || out[3] != 4 {
		t.Fatalf("pop = %d %v", n, out)
	}
	// Wraps around the mask: 2 left + 5 new = 7 ≤ 8.
	if !rb.Push([]float32{7, 8, 9, 10, 11}) {
		t.Fatal("push after pop refused")
	}
	out = make([]float32, 16)
	// The dropped {7,8,9} left a gap at stream index 6, so the next pops
	// are 5,6, then 3 samples of silence, then the new samples.
	n, gap := rb.Pop(out)
	if n != 2 || gap != 0 || out[0] != 5 || out[1] != 6 {
		t.Fatalf("pop up to the gap = %d,%d %v, want 5,6 then stop", n, gap, out[:n])
	}
	if n, gap = rb.Pop(out); n != 0 || gap != 3 {
		t.Fatalf("pop at the gap = %d samples, %d silence; want 0, 3", n, gap)
	}
	n, _ = rb.Pop(out)
	want := []float32{7, 8, 9, 10, 11}
	if n != len(want) {
		t.Fatalf("pop = %d, want %d", n, len(want))
	}
	for i, v := range want {
		if out[i] != v {
			t.Fatalf("out[%d] = %v, want %v (wraparound order)", i, out[i], v)
		}
	}
}

// TestWavCheckpointSurvivesCrash: after a checkpoint the file on disk must
// already be a complete WAV describing every sample written — the state a
// crash would leave behind, since close never runs.
func TestWavCheckpointSurvivesCrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "take.wav")
	w, err := newWavWriter(path, 48000)
	if err != nil {
		t.Fatal(err)
	}
	defer w.f.Close() // no w.close(): simulate the process dying

	if err := w.writeSamples(make([]float32, 9600)); err != nil {
		t.Fatal(err)
	}
	if err := w.checkpoint(); err != nil {
		t.Fatal(err)
	}
	riff, data, n := wavSizes(t, path)
	if data != 9600*2 || riff != 36+data || n != wavHeaderSize+int64(data) {
		t.Fatalf("after checkpoint: riff=%d data=%d file=%d, want data=%d", riff, data, n, 9600*2)
	}

	// Writing continues at the end (pwrite did not move the offset), and the
	// next checkpoint grows the sizes to match.
	if err := w.writeSamples(make([]float32, 400)); err != nil {
		t.Fatal(err)
	}
	if err := w.checkpoint(); err != nil {
		t.Fatal(err)
	}
	if _, data, n = wavSizes(t, path); data != 10000*2 || n != wavHeaderSize+int64(data) {
		t.Fatalf("second checkpoint: data=%d file=%d", data, n)
	}
}

func TestWavSampleConversion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conv.wav")
	w, err := newWavWriter(path, 48000)
	if err != nil {
		t.Fatal(err)
	}
	in := []float32{0, 1, -1, 2, -2, 0.5, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))}
	want := []int16{0, 32767, -32767, 32767, -32767, 16383, 0, 32767, -32767}
	if err := w.writeSamples(in); err != nil {
		t.Fatal(err)
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	for i, v := range want {
		got := int16(binary.LittleEndian.Uint16(b[wavHeaderSize+i*2:]))
		if got != v {
			t.Errorf("sample %d (%v): got %d, want %d", i, in[i], got, v)
		}
	}
}

// TestWavRefusesSizeOverflow: past ~4 GiB the uint32 size fields would wrap
// and the take would read back as a few seconds long. The writer refuses
// instead (the drain then finalizes a valid file).
func TestWavRefusesSizeOverflow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.wav")
	w, err := newWavWriter(path, 48000)
	if err != nil {
		t.Fatal(err)
	}
	defer w.f.Close()
	w.samples = maxWavDataBytes/2 - 1 // pretend ~6 h are already on disk
	if err := w.writeSamples([]float32{0, 0}); err != errWavFull {
		t.Fatalf("got %v, want errWavFull", err)
	}
}

// TestRecorderEndToEnd drives the real drain goroutine: what the audio thread
// pushes must all land in a valid WAV, and Seconds must match the frames.
func TestRecorderEndToEnd(t *testing.T) {
	rec, err := Start(t.TempDir(), 48000)
	if err != nil {
		t.Fatal(err)
	}
	block := make([]float32, 256*2)
	for i := range block {
		block[i] = 0.25
	}
	const blocks = 200 // 51200 frames ≈ 1.07 s
	for range blocks {
		rec.Push(block)
		time.Sleep(50 * time.Microsecond) // let the drain keep pace, as a real callback would
	}
	path, seconds := rec.Stop()
	if rec.Err() != nil {
		t.Fatalf("drain error: %v", rec.Err())
	}
	if rec.Dropped() != 0 {
		t.Fatalf("dropped %d blocks in an unloaded test", rec.Dropped())
	}
	frames := blocks * 256
	if want := float64(frames) / 48000; math.Abs(seconds-want) > 1e-9 {
		t.Fatalf("seconds = %v, want %v", seconds, want)
	}
	_, data, n := wavSizes(t, path)
	if data != uint32(frames*4) || n != wavHeaderSize+int64(data) {
		t.Fatalf("data=%d file=%d, want data=%d", data, n, frames*4)
	}
}

// TestBackToBackTakesNeverOverwrite: two takes started within the same
// second used to share a filename, and os.Create truncated the first.
func TestBackToBackTakesNeverOverwrite(t *testing.T) {
	dir := t.TempDir()
	first, err := Start(dir, 48000)
	if err != nil {
		t.Fatal(err)
	}
	first.Push(make([]float32, 512))
	firstPath, _ := first.Stop()

	second, err := Start(dir, 48000)
	if err != nil {
		t.Fatal(err)
	}
	secondPath, _ := second.Stop()

	if firstPath == secondPath {
		t.Fatalf("both takes wrote %s", firstPath)
	}
	if _, data, _ := wavSizes(t, firstPath); data != 512*2 {
		t.Fatalf("first take was clobbered: data=%d, want %d", data, 512*2)
	}
}

// TestRingGapsBecomeSilence (N-041): dropped spans come back from Pop as
// silence at the point they were dropped. Consecutive drops merge into one
// gap; a gap still open at the end is the trailing gap; a full marker queue
// falls back to splicing and says so.
func TestRingGapsBecomeSilence(t *testing.T) {
	rb := newF32Ring(8)
	rb.Push([]float32{1, 2, 3, 4})
	rb.Push([]float32{0, 0, 0, 0, 0}) // dropped (4+5 > 8): gap opens at index 4
	rb.Push([]float32{0, 0})          // fits? 4+2 = 6 ≤ 8: accepted, closes the 5-sample gap
	out := make([]float32, 16)
	var got []float32
	for {
		n, gap := rb.Pop(out)
		if n == 0 && gap == 0 {
			break
		}
		got = append(got, out[:n]...)
		for range gap {
			got = append(got, -1) // mark silence so it's visible in the check
		}
	}
	want := []float32{1, 2, 3, 4, -1, -1, -1, -1, -1, 0, 0}
	if len(got) != len(want) {
		t.Fatalf("stream = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("stream = %v, want %v", got, want)
		}
	}

	// Two drops in a row at one position merge; nothing closes them.
	rb.Push(make([]float32, 8)) // fills the ring
	rb.Push(make([]float32, 3)) // dropped
	rb.Push(make([]float32, 2)) // dropped, same position
	if g := rb.TrailingGap(); g != 5 {
		t.Fatalf("trailing gap = %d, want 5 (3+2 merged)", g)
	}

	// Marker queue full: the gap is spliced and counted. The consumer never
	// pops, so no marker is consumed; an empty push is always accepted and
	// publishes the gap the dropped one just opened.
	rb = newF32Ring(4)
	rb.Push(make([]float32, 4)) // full
	for range gapMarkers + 1 {
		rb.Push(make([]float32, 1)) // dropped
		rb.Push(nil)                // accepted: publishes a marker
	}
	if rb.Spliced() != 1 {
		t.Fatalf("spliced = %d, want 1 (the 65th marker had no room)", rb.Spliced())
	}
}

// TestRecorderKeepsTimelineThroughDrops (N-041): with a ring far too small
// for the push rate, blocks drop, and every pushed block must still occupy
// its own place in the file, as itself or as silence. Which blocks drop
// depends on scheduling; the timeline must hold either way.
func TestRecorderKeepsTimelineThroughDrops(t *testing.T) {
	rec, err := start(t.TempDir(), 48000, 1024, "bounce")
	if err != nil {
		t.Fatal(err)
	}
	// Three bursts, each far bigger than the ring, with pauses that let the
	// drain (20 ms poll) empty it. Each burst after the first closes the
	// previous burst's gap, so gaps land mid-take (markers) and at the end
	// (the trailing gap), not only the latter.
	const blocks, frames = 60, 128
	for i := range blocks {
		if i > 0 && i%20 == 0 {
			time.Sleep(60 * time.Millisecond)
		}
		b := make([]float32, frames*2)
		for j := range b {
			b[j] = float32(i+1) / 100 // block i's signature level
		}
		rec.Push(b)
	}
	path, seconds := rec.Stop()
	if rec.Err() != nil {
		t.Fatal(rec.Err())
	}
	if rec.Dropped() == 0 {
		t.Skip("no block dropped on this run; nothing to check")
	}
	if want := float64(blocks*frames) / 48000; math.Abs(seconds-want) > 1e-9 {
		t.Fatalf("seconds = %v, want %v (drops count as silence)", seconds, want)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pcm := raw[wavHeaderSize:]
	if len(pcm) != blocks*frames*2*2 {
		t.Fatalf("data = %d bytes, want %d: the file lost or gained samples", len(pcm), blocks*frames*4)
	}
	silent := 0
	for i := range blocks {
		lvl := int16(float32(i+1) / 100 * 32767)
		blk := pcm[i*frames*4 : (i+1)*frames*4]
		first := int16(binary.LittleEndian.Uint16(blk))
		if first != 0 && first != lvl {
			t.Fatalf("block %d starts with %d, want %d or silence: blocks shifted", i, first, lvl)
		}
		for k := 0; k < len(blk); k += 2 {
			if int16(binary.LittleEndian.Uint16(blk[k:])) != first {
				t.Fatalf("block %d is mixed at sample %d: a gap landed mid-block", i, k/2)
			}
		}
		if first == 0 {
			silent++
		}
	}
	if uint64(silent) != rec.Dropped() {
		t.Fatalf("%d silent blocks, %d dropped", silent, rec.Dropped())
	}
	// A burst's first blocks fit the empty ring, so audio follows silence
	// somewhere: proof a gap was filled mid-take, not only at the end.
	if first := int16(binary.LittleEndian.Uint16(pcm[20*frames*4:])); first == 0 {
		t.Fatalf("block 20 (first of the second burst) is silent; the drain didn't catch up in the pause")
	}
}

// TestRingSizedByTime (N-045): the ring holds the same stall time at any
// rate. It was a fixed 1<<18 samples, only 0.7 s at 192 kHz.
func TestRingSizedByTime(t *testing.T) {
	for _, rate := range []int{44100, 48000, 96000, 192000} {
		rec, err := Start(t.TempDir(), rate)
		if err != nil {
			t.Fatal(err)
		}
		secs := float64(len(rec.ring.buf)) / float64(rate*2)
		rec.Stop()
		if secs < ringSlackSeconds {
			t.Errorf("%d Hz: ring holds %.2f s, want ≥ %.1f", rate, secs, ringSlackSeconds)
		}
		if rate <= 48000 && len(rec.ring.buf) != 1<<18 {
			t.Errorf("%d Hz: ring = %d samples, want 1<<18 as before", rate, len(rec.ring.buf))
		}
	}
}
