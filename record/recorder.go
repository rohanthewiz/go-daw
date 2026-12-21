package record

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rohanthewiz/logger"
	"github.com/rohanthewiz/serr"
)

// Recorder bounces the master bus to a WAV file.
//
//	audio callback ──Push──► F32Ring ──Pop──► drain goroutine ──► bufio ──► disk
//
// The ring is the load-bearing piece: it decouples the realtime thread
// (which can never wait on disk) from file I/O (which occasionally stalls
// for tens of milliseconds). ~2.7 s of ring slack (ringSlackSeconds)
// absorbs those stalls.
type Recorder struct {
	ring    *f32Ring
	done    chan struct{} // closed when the drain goroutine has fully flushed
	stop    atomic.Bool
	path    string
	frames  atomic.Uint64 // frames pushed, dropped ones included (they are written as silence)
	started time.Time
	rate    int

	// failErr holds the write error that ended the drain early (disk full,
	// volume unplugged, WAV size limit). nil while healthy. The engine still
	// holds the recorder in that state, so without this the UI would keep
	// showing a running take that is no longer reaching disk.
	failErr atomic.Pointer[error]
}

// maxTakeSuffix bounds the collision search in Start. Reaching it would
// take 99 takes started inside one second.
const maxTakeSuffix = 99

// checkpointEvery is how many 20 ms drain polls pass between header
// checkpoints (~1 s): often enough that a crash loses at most a second of
// the take, rare enough that the extra flush + two pwrites cost nothing.
const checkpointEvery = 50

// Start creates recordings/bounce-<timestamp>.wav and launches the drain
// goroutine. The returned Recorder is ready to receive Push immediately.
func Start(dir string, sampleRate int) (*Recorder, error) {
	return StartNamed(dir, sampleRate, "bounce")
}

// StartNamed is Start with the file name's prefix chosen by the caller:
// <prefix>-<timestamp>.wav. Lesson takes (N-013) use lesson-<slug>, so a
// player's passes sort together by lesson in the recordings folder rather
// than mixing with REC bounces. The prefix becomes part of a path, so it is
// held to lowercase ASCII letters, digits and dashes: no separators, no
// dots, nothing a request could steer out of the folder.
func StartNamed(dir string, sampleRate int, prefix string) (*Recorder, error) {
	if !validPrefix(prefix) {
		return nil, serr.New("invalid take name prefix", "prefix", prefix)
	}
	return start(dir, sampleRate, int(float64(sampleRate)*2*ringSlackSeconds), prefix)
}

// maxPrefixLen keeps a take's file name well inside every filesystem's
// 255-byte limit once the timestamp, suffix and extension are added.
const maxPrefixLen = 64

// validPrefix reports whether p is a safe file-name prefix: 1..64 bytes of
// [a-z0-9-], not starting with a dash (a name like "-x.wav" reads as a flag
// to most command-line tools a player might point at the folder).
func validPrefix(p string) bool {
	if p == "" || len(p) > maxPrefixLen || p[0] == '-' {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// ringSlackSeconds is how much disk stall the ring rides out, in time
// rather than samples (N-045). It was a fixed 1<<18 samples: 2.7 s of
// stereo at 48 kHz but only 0.7 s at 192 kHz. newF32Ring rounds up to a
// power of two, so at 44.1 and 48 kHz this is still exactly 1<<18.
const ringSlackSeconds = 2.5

// start is StartNamed with the ring size as a parameter, so tests can force
// overruns with a small one. prefix must already be valid.
func start(dir string, sampleRate, ringSamples int, prefix string) (*Recorder, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, serr.Wrap(err, "dir", dir)
	}
	// Take names keep the second-resolution timestamp people already see in
	// their recordings folder; a take that would collide (stop and restart
	// within one second) gets a -2, -3, … suffix. newWavWriter opens with
	// O_EXCL, so the existence check and the create are one atomic step —
	// no window in which a second start could claim the same name.
	stamp := prefix + "-" + time.Now().Format("20060102-150405")
	var (
		w    *wavWriter
		path string
		err  error
	)
	for n := 1; n <= maxTakeSuffix; n++ {
		path = filepath.Join(dir, stamp+".wav")
		if n > 1 {
			path = filepath.Join(dir, stamp+"-"+strconv.Itoa(n)+".wav")
		}
		w, err = newWavWriter(path, sampleRate)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return nil, serr.Wrap(err)
	}

	rec := &Recorder{
		ring:    newF32Ring(ringSamples),
		done:    make(chan struct{}),
		path:    path,
		started: time.Now(),
		rate:    sampleRate,
	}

	go rec.drain(w)
	logger.Info("Recording started", "path", path)
	return rec, nil
}

// Push feeds interleaved master-bus samples. Audio thread; wait-free.
// Dropped blocks count toward the duration too: the ring has them written
// as silence (N-041), so the file runs as long as the take did. Seconds
// subtracts the rare span that had to be spliced instead.
func (rec *Recorder) Push(interleaved []float32) {
	rec.ring.Push(interleaved)
	rec.frames.Add(uint64(len(interleaved) / 2))
}

// drain pumps ring -> disk until stopped, then flushes the remainder.
func (rec *Recorder) drain(w *wavWriter) {
	defer close(rec.done)
	buf := make([]float32, 8192)

	fail := func(err error) bool {
		logger.LogErr(err, "msg", "recording write failed; stopping drain")
		rec.failErr.Store(&err)
		return false
	}
	// flush writes everything the ring holds, with the silence for any
	// dropped span at the point it was dropped (see f32Ring).
	flush := func() bool {
		for {
			n, silence := rec.ring.Pop(buf)
			if silence > 0 {
				if err := w.writeSilence(silence); err != nil {
					return fail(err)
				}
				continue
			}
			if n == 0 {
				return true
			}
			if err := w.writeSamples(buf[:n]); err != nil {
				return fail(err)
			}
		}
	}

	for polls := 1; !rec.stop.Load(); polls++ {
		if !flush() {
			// Finalize what made it to disk: the header is patched to the
			// samples actually written, so the partial take stays playable.
			if err := w.close(); err != nil {
				logger.LogErr(err, "msg", "closing WAV file after write failure")
			}
			return
		}
		if polls%checkpointEvery == 0 {
			if err := w.checkpoint(); err != nil {
				logger.LogErr(err, "msg", "recording checkpoint failed; stopping drain")
				rec.failErr.Store(&err)
				w.close()
				return
			}
		}
		// 20ms poll ≈ 1920 frames at 48k — far inside the ring's slack.
		time.Sleep(20 * time.Millisecond)
	}
	// Final drain after the producer has been detached, then the silence
	// for blocks dropped after the last accepted one (no later push closed
	// that gap, so it has no marker), keeping the file as long as the take.
	if flush() {
		if g := rec.ring.TrailingGap(); g > 0 {
			if err := w.writeSilence(g); err != nil {
				fail(err)
			}
		}
	}

	if err := w.close(); err != nil {
		logger.LogErr(err, "msg", "closing WAV file")
	}
	if o := rec.ring.Overruns(); o > 0 {
		logger.Info("Recording had blocks written as silence (disk could not keep up)", "overruns", int(o))
	}
}

// Stop ends the recording and blocks until the file is fully written.
// The caller must detach the recorder from the engine BEFORE calling Stop
// (swap the atomic pointer to nil) so no Push races the final flush.
func (rec *Recorder) Stop() (path string, seconds float64) {
	rec.stop.Store(true)
	<-rec.done
	logger.Info("Recording stopped", "path", rec.path)
	return rec.path, rec.Seconds()
}

// Path returns the output file path.
func (rec *Recorder) Path() string { return rec.path }

// Dropped reports how many blocks the audio thread had to drop because the
// ring was full (disk could not keep up). Each is written as silence in
// place, an audible gap that keeps the timeline, so the UI reports it at
// stop. Safe from any goroutine.
func (rec *Recorder) Dropped() uint64 { return rec.ring.Overruns() }

// Err returns the error that stopped the drain early, or nil while the take
// is healthy. Safe from any goroutine.
func (rec *Recorder) Err() error {
	if p := rec.failErr.Load(); p != nil {
		return *p
	}
	return nil
}

// Seconds returns the recorded duration so far: what the file will hold,
// silence for dropped blocks included, minus any span spliced out.
func (rec *Recorder) Seconds() float64 {
	return float64(rec.frames.Load()-rec.ring.Spliced()/2) / float64(rec.rate)
}
