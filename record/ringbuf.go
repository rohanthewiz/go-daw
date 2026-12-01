package record

import "sync/atomic"

// f32Ring is a single-producer/single-consumer lock-free ring buffer of
// float32 samples. The producer is the audio callback (recording tap); the
// consumer is the recorder's drain goroutine. SPSC is the one ring topology
// that needs no CAS loops: each side owns exactly one index, so a plain
// atomic load of the *other* side's index gives a safe conservative view.
//
// Indices increase monotonically and are masked onto the power-of-two
// buffer; monotonic counters sidestep the classic "full vs empty look the
// same" ambiguity without sacrificing a slot.
//
// On overflow the producer DROPS the block and counts it. Dropping is the
// only realtime-safe choice — blocking the audio thread to preserve a
// recording would trade a file glitch for an audible one.
//
// Dropped audio is not spliced out (N-041): the ring remembers where each
// dropped span sat in the stream and how long it was, and Pop hands the
// consumer that much silence at exactly that point. A take with a disk stall
// then keeps its timeline: everything after the gap stays where it was
// played, so it still lines up with a click track or a second take.
//
//	samples:  ─────[accepted]─────│ dropped (n) │─────[accepted]─────
//	ring:     ─────[accepted]─────┼─────[accepted]─────
//	                              ▲ gap marker {pos, n}
//	file:     ─────[accepted]─────│ n zeros     │─────[accepted]─────
//
// Gap bookkeeping, producer side: consecutive drops at the same write
// position grow one open gap (gapPos/gapLen). The next accepted push
// publishes it into the marker queue *before* publishing its own samples,
// so a consumer that can see samples past the gap can see the marker too.
// A gap still open when the take stops is read once by the consumer after
// the producer is detached (TrailingGap).
type f32Ring struct {
	buf      []float32
	mask     uint64
	w        atomic.Uint64 // written samples (producer-owned)
	r        atomic.Uint64 // read samples (consumer-owned)
	overruns atomic.Uint64

	// Open gap (producer-owned; atomics so the consumer can read the
	// trailing one after the producer is detached).
	gapPos atomic.Uint64 // write index the open gap sits at
	gapLen atomic.Uint64 // samples dropped there; 0 = no open gap

	// Published gap markers: an SPSC queue of its own. A full queue (the
	// consumer stalled through gapMarkers separate drop episodes) falls
	// back to splicing that gap out, counted in spliced.
	marks   [gapMarkers]gapMark
	markW   atomic.Uint64 // producer-owned
	markR   atomic.Uint64 // consumer-owned
	spliced atomic.Uint64 // dropped samples that could not be marked
}

// gapMark is one dropped span: n samples of silence belong before the
// sample at stream index pos.
type gapMark struct{ pos, n uint64 }

// gapMarkers bounds the marker queue. Each marker is a separate drop
// episode the consumer hasn't reached yet; 64 of them would take a disk
// stall long enough to have dropped far more than the ring holds anyway.
const gapMarkers = 64

// newF32Ring rounds capacity up to a power of two. Start sizes it by time
// (ringSlackSeconds): 1<<18 samples, ~2.7 s of stereo at 48 kHz, enough
// slack to ride out any plausible disk stall.
func newF32Ring(minCapacity int) *f32Ring {
	capacity := 1
	for capacity < minCapacity {
		capacity <<= 1
	}
	return &f32Ring{
		buf:  make([]float32, capacity),
		mask: uint64(capacity - 1),
	}
}

// Push appends samples; drops the whole slice if it doesn't fit (audio
// thread), remembering the dropped span so it is written as silence.
// Reports whether the samples were accepted.
func (rb *f32Ring) Push(p []float32) bool {
	w := rb.w.Load()
	r := rb.r.Load()
	if int(w-r)+len(p) > len(rb.buf) {
		rb.overruns.Add(1)
		// Grow the open gap, or open one here. A gap is only ever open at
		// the current write index: any accepted push closes it first.
		if rb.gapLen.Load() == 0 {
			rb.gapPos.Store(w)
		}
		rb.gapLen.Add(uint64(len(p)))
		return false
	}
	if n := rb.gapLen.Load(); n > 0 {
		rb.publishGap(rb.gapPos.Load(), n)
		rb.gapLen.Store(0)
	}
	for _, s := range p {
		rb.buf[w&rb.mask] = s
		w++
	}
	rb.w.Store(w) // publish after the data (and any gap marker) is in place
	return true
}

// publishGap queues a marker (producer). Wait-free; a full queue splices.
func (rb *f32Ring) publishGap(pos, n uint64) {
	mw := rb.markW.Load()
	if mw-rb.markR.Load() >= gapMarkers {
		rb.spliced.Add(n)
		return
	}
	rb.marks[mw%gapMarkers] = gapMark{pos, n}
	rb.markW.Store(mw + 1)
}

// Pop fills p with up to len(p) samples, returning how many were read, or
// returns n == 0 and silence > 0 when the stream has reached a dropped
// span: the consumer writes that many zero samples, then pops again
// (consumer goroutine). Samples never cross a gap in one call.
func (rb *f32Ring) Pop(p []float32) (n int, silence uint64) {
	r := rb.r.Load()
	w := rb.w.Load()
	// Markers are read after w: the producer publishes a marker before the
	// samples behind it, so any sample visible past a gap has its marker
	// visible too.
	avail := w - r
	if mr := rb.markR.Load(); mr < rb.markW.Load() {
		m := rb.marks[mr%gapMarkers]
		if m.pos == r {
			rb.markR.Store(mr + 1)
			return 0, m.n
		}
		if m.pos-r < avail {
			avail = m.pos - r // stop at the gap; the next Pop returns it
		}
	}
	n = int(avail)
	if n > len(p) {
		n = len(p)
	}
	for i := 0; i < n; i++ {
		p[i] = rb.buf[r&rb.mask]
		r++
	}
	rb.r.Store(r)
	return n, 0
}

// TrailingGap returns the samples dropped after the last accepted push: a
// gap no later push closed, so it was never marked. Consumer only, once the
// producer is detached and the ring has been drained.
func (rb *f32Ring) TrailingGap() uint64 { return rb.gapLen.Load() }

// Overruns reports how many pushes were dropped due to a full ring.
func (rb *f32Ring) Overruns() uint64 { return rb.overruns.Load() }

// Spliced reports dropped samples that were cut out rather than written as
// silence (marker queue full).
func (rb *f32Ring) Spliced() uint64 { return rb.spliced.Load() }
