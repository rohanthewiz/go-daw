package mixer

import (
	"math"
	"sync/atomic"
)

// Meter publishes per-side peak and RMS levels from the audio thread to the
// UI. Both float32 values for one side are packed into a single
// atomic.Uint64 (peak in the high 32 bits, RMS in the low 32) so a reader
// can never observe a peak from one block paired with an RMS from another.
//
// clips counts blocks that reached full scale (N-029). The published peak
// decays ~0.92 per block, so by the next UI frame (~80 ms, 15 blocks later)
// a single over has fallen ~10 dB: the UI cannot see a clip from the peak.
// A count can't be missed: readers latch when it grows since they last
// looked, however long ago that was.
type Meter struct {
	l, r  atomic.Uint64
	clips atomic.Uint64
}

// clipLevel is full scale: the meter's top, and where a fixed-point
// converter or the WAV writer would clip.
const clipLevel = 1.0

func pack(peak, rms float32) uint64 {
	return uint64(math.Float32bits(peak))<<32 | uint64(math.Float32bits(rms))
}

func unpack(v uint64) (peak, rms float32) {
	return math.Float32frombits(uint32(v >> 32)), math.Float32frombits(uint32(v))
}

// StoreBlock computes and publishes levels for one block. Audio thread.
// Peak decays exponentially across blocks (~0.92 per block) so the UI meter
// falls smoothly instead of snapping to zero between transients.
func (m *Meter) StoreBlock(l, r []float32) {
	prevPeakL, _ := unpack(m.l.Load())
	prevPeakR, _ := unpack(m.r.Load())
	peakL, rmsL, overL := blockLevels(l, prevPeakL)
	peakR, rmsR, overR := blockLevels(r, prevPeakR)
	m.l.Store(pack(peakL, rmsL))
	m.r.Store(pack(peakR, rmsR))
	if overL || overR {
		m.clips.Add(1) // wait-free; one per block, not per sample
	}
}

// blockLevels returns the side's published peak (this block's, or the
// decayed previous one if higher), its RMS, and whether this block itself
// reached clipLevel (judged before the decay merge, so an old over can't
// count twice).
func blockLevels(buf []float32, prevPeak float32) (peak, rms float32, over bool) {
	decayed := prevPeak * 0.92
	sum := 0.0
	peak = 0
	for _, s := range buf {
		if s < 0 {
			s = -s
		}
		if s > peak {
			peak = s
		}
		sum += float64(s) * float64(s)
	}
	over = peak >= clipLevel
	if decayed > peak {
		peak = decayed
	}
	rms = float32(math.Sqrt(sum / float64(max(len(buf), 1))))
	return peak, rms, over
}

// Clips returns how many blocks have reached full scale since the meter was
// created. Wait-free; safe from any goroutine.
func (m *Meter) Clips() uint64 { return m.clips.Load() }

// Levels returns (peakL, rmsL, peakR, rmsR). Wait-free; safe from any goroutine.
func (m *Meter) Levels() (pl, rl, pr, rr float32) {
	pl, rl = unpack(m.l.Load())
	pr, rr = unpack(m.r.Load())
	return
}
