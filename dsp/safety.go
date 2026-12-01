package dsp

// NonFinite reports whether any sample in l or r is NaN or ±Inf. Audio-thread
// safe: no allocation, no branches beyond the loop.
//
// Why this exists: every recursive processor in this package (biquad state,
// envelope followers, reverb combs) feeds its output back into itself. One
// non-finite sample — from a third-party .so plugin, a corrupt float WAV, or
// a filter pushed past stability — is therefore not a one-off glitch: it
// latches into that state forever. Downstream it is worse still: the master
// limiter's envelope goes NaN (the whole console falls silent until restart)
// and a NaN meter level makes encoding/json refuse the SSE frame, freezing
// every open tab's meters. Callers use this check to contain a fault to the
// strip that produced it.
//
// The x-x != 0 test covers both failure kinds in one compare: it is exactly 0
// for every finite x, and NaN (which compares unequal to everything) for NaN
// and for ±Inf (Inf-Inf = NaN). It avoids math.IsNaN/IsInf's float64
// conversions in what is otherwise a tight float32 scan.
func NonFinite(l, r []float32) bool {
	for i := range l {
		if l[i]-l[i] != 0 || r[i]-r[i] != 0 {
			return true
		}
	}
	return false
}

// Finite reports whether v is neither NaN nor ±Inf. Control-plane helper for
// validating parameter values before they reach a ParamCell: clamping alone
// does not help, because every comparison against NaN is false, so a NaN
// sails straight through a min/max clamp.
func Finite(v float64) bool { return v-v == 0 }

// Denormal flushing (N-045).
//
// Every recursive processor here decays geometrically toward zero in
// silence: reverb combs and allpasses, biquad state, envelope followers,
// the delay module's feedback line. Geometric decay never reaches zero; it
// walks down into the subnormal range (below ~1.2e-38 for float32, ~2.2e-308
// for float64), and on Intel CPUs every arithmetic op on a subnormal takes a
// microcode assist, often 50-100x slower. A console left idle with the
// reverb on can then cost far more CPU in silence than while playing, and
// overrun the audio deadline. Apple Silicon handles subnormals at full
// speed, which is why this was invisible on the M3 it was measured on. Go
// has no portable way to set the CPU's flush-to-zero mode, so state is
// flushed by hand where it is stored.
//
// denormalFloor is ~-300 dBFS: far below anything audible or any 24-bit
// converter's floor, far above the subnormal range in either precision.
// Snapping state under it to exactly 0 ends the decay: with zero input, a
// zero state stays exactly zero, so the next op is never subnormal.
const denormalFloor = 1e-15

// FlushDenormal returns 0 for |x| < denormalFloor, else x. Audio-thread
// safe; one compare pair, no branches mispredicted in steady state.
func FlushDenormal(x float64) float64 {
	if x < denormalFloor && x > -denormalFloor {
		return 0
	}
	return x
}

// FlushDenormal32 is FlushDenormal for float32 state (delay lines).
func FlushDenormal32(x float32) float32 {
	if x < denormalFloor && x > -denormalFloor {
		return 0
	}
	return x
}
