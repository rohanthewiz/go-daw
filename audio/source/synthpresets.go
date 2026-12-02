package source

import "math"

// PolySynth timbre presets. Each preset is a small additive recipe (up to
// synthMaxPartials sine partials) plus an envelope shape. Additive keeps the
// synth zero-asset and allocation-free: a timbre is just a handful of
// numbers, so the whole table lives in package data and the audio thread
// only ever indexes it.
//
// The table is append-only. Scenes persist a preset by index
// (SourceState.Preset), so reordering or removing an entry would silently
// change the sound of every saved scene that used the moved slot. Index 0 is
// the original four-harmonic piano and must stay so: a zero index is also
// what an older scene (no "preset" field) decodes to.

// synthMaxPartials caps the additive partial count. It sizes the fixed
// per-voice arrays, so it is also the worst-case oscillator count per voice
// per sample: 16 voices × 8 partials × 48 kHz ≈ 6M partial-samples/s. Each
// is a phasor rotation rather than a sin() call (see voice.pc), which puts
// the full pool under 1% of one 256-frame block on an M3, down from ~4%
// with math.Sin (BenchmarkPolySynthFullPool, N-046).
const synthMaxPartials = 8

// partialDef is one sine component of a preset.
type partialDef struct {
	ratio float64 // frequency as a multiple of the note's fundamental (may be inharmonic)
	amp   float64 // relative amplitude; the table normalizes loudness, so only ratios between partials matter
	// damp is this partial's own extra decay, in seconds to -60 dB, layered
	// on top of the voice envelope (0 = none). Making upper partials die
	// faster than the fundamental is what turns a static organ-like tone
	// into a plucked or struck one: brightness at the strike that mellows as
	// the note rings.
	damp float64
}

// presetDef is the human-authored form of a preset; compilePresets turns it
// into the fixed-array synthPreset the audio thread reads.
type presetDef struct {
	name     string
	partials []partialDef // must be in strictly ascending ratio order (Nyquist cut relies on it)

	attack  float64 // seconds, linear ramp to full level
	decay   float64 // seconds to -60 dB of the distance to the sustain level
	sustain float64 // 0..1 level the decay settles at while held; 0 = percussive (piano-like)
	release float64 // seconds to -60 dB after note-off (or pedal-up)

	// keyTrack shortens decay (and partial damping) with pitch: the base
	// times apply at C2 (MIDI 36) and halve every two octaves, as real
	// strings and bars do. Percussive presets want it; sustained ones
	// (organ, pad) don't, since their held level shouldn't depend on pitch.
	keyTrack bool
}

// synthPresetDefs is the authored table. Numbers are by ear-informed
// convention rather than measured from instruments; each entry notes the
// idea it is going for.
var synthPresetDefs = []presetDef{
	{
		// 0: the original tone, unchanged to within float rounding (pinned
		// by TestPianoPresetMatchesOriginalTone): four harmonics with roughly
		// 1/f rolloff, 3 ms hammer attack, 8 s key-tracked decay, no sustain.
		name: "piano",
		partials: []partialDef{
			{1, 1, 0}, {2, 0.5, 0}, {3, 0.25, 0}, {4, 0.12, 0},
		},
		attack: 0.003, decay: 8, sustain: 0, release: 0.15, keyTrack: true,
	},
	{
		// Tine-style electric piano: a mellow, nearly sinusoidal body plus a
		// high 7th-harmonic "tine" that flashes at the strike and is gone in
		// a fifth of a second — the bark that makes it read as electric.
		name: "e.piano",
		partials: []partialDef{
			{1, 1, 0}, {2, 0.4, 1.2}, {3, 0.1, 0.6}, {7, 0.25, 0.2},
		},
		attack: 0.002, decay: 7, sustain: 0, release: 0.12, keyTrack: true,
	},
	{
		// Drawbar organ: octave-and-fifth harmonics at fixed levels, instant
		// on/off, and full sustain — organs don't decay while a key is held.
		// No sub-octave partial: with every partial a multiple of f/2 the ear
		// would hear the note an octave low.
		name: "organ",
		partials: []partialDef{
			{1, 1, 0}, {2, 0.8, 0}, {3, 0.5, 0}, {4, 0.45, 0}, {6, 0.25, 0}, {8, 0.3, 0},
		},
		attack: 0.006, decay: 1, sustain: 1, release: 0.06,
	},
	{
		// Pad: a band-limited saw (1/n harmonics) with the two lowest
		// partials doubled about 7 cents sharp. The near-unison pairs beat
		// slowly against each other — a free ensemble/chorus effect without
		// a modulation stage. Slow swell in, long tail out.
		name: "pad",
		partials: []partialDef{
			{1, 1, 0}, {1.004, 0.7, 0}, {2, 0.5, 0}, {2.008, 0.35, 0},
			{3, 0.33, 0}, {4, 0.25, 0}, {5, 0.2, 0}, {6, 0.16, 0},
		},
		attack: 0.35, decay: 1.5, sustain: 0.8, release: 0.8,
	},
	{
		// Plucked string: a bright saw-like spectrum where each harmonic
		// damps faster than the one below it, so the note starts twangy and
		// rounds off toward a sine — the core of a harp/guitar pluck.
		name: "pluck",
		partials: []partialDef{
			{1, 1, 0}, {2, 0.6, 1.2}, {3, 0.45, 0.7}, {4, 0.35, 0.45},
			{5, 0.28, 0.3}, {6, 0.22, 0.22}, {7, 0.18, 0.17}, {8, 0.15, 0.13},
		},
		attack: 0.001, decay: 4, sustain: 0, release: 0.1, keyTrack: true,
	},
	{
		// Bell: the modal ratios of a free metal bar (1 : 2.756 : 5.404 :
		// 8.933, glockenspiel-like). Inharmonic partials are what make the
		// ear hear "metal" rather than "string"; the upper modes ring off
		// quickly, and release is long because a struck bar keeps ringing
		// after the key is let go.
		name: "bell",
		partials: []partialDef{
			{1, 1, 0}, {2.756, 0.55, 1.6}, {5.404, 0.35, 0.7}, {8.933, 0.25, 0.35},
		},
		attack: 0.001, decay: 6, sustain: 0, release: 0.4, keyTrack: true,
	},
	{
		// Flute: almost a pure sine with a breath-soft swell and a held
		// level slightly under the attack peak.
		name: "flute",
		partials: []partialDef{
			{1, 1, 0}, {2, 0.18, 0}, {3, 0.08, 0},
		},
		attack: 0.06, decay: 0.4, sustain: 0.85, release: 0.12,
	},
	{
		// Reed: odd-harmonic-dominant spectrum (a closed-pipe clarinet
		// signature) with a trace of 2nd harmonic so it isn't a pure square.
		name: "reed",
		partials: []partialDef{
			{1, 1, 0}, {2, 0.06, 0}, {3, 0.5, 0}, {5, 0.3, 0}, {7, 0.18, 0}, {9, 0.1, 0},
		},
		attack: 0.03, decay: 0.5, sustain: 0.9, release: 0.08,
	},
}

// synthPreset is the compiled form the audio thread reads: fixed-size arrays
// (no slice headers to chase, nothing to allocate) and loudness-normalized
// amplitudes.
type synthPreset struct {
	name  string
	n     int // partials in use
	ratio [synthMaxPartials]float64
	amp   [synthMaxPartials]float64 // normalized: equal RMS across presets
	damp  [synthMaxPartials]float64

	attack, decay, sustain, release float64
	keyTrack                        bool
}

// synthPresets is compiled once at package init — never on the audio thread.
var synthPresets = compilePresets(synthPresetDefs)

// pianoRefRMS is the RMS of the original tone at full envelope: harmonics
// 1, .5, .25, .12 scaled by its hand-picked 0.53 peak normalizer. Every
// preset is scaled to this same RMS so switching presets doesn't jump the
// channel level, and the piano preset's gain comes out at exactly that
// historical 0.53.
//
// RMS (not peak) is the matching criterion because perceived loudness tracks
// energy far better than peak: normalizing by peak would leave the
// many-partial presets (pad, pluck) ~6 dB quieter than the near-sine ones.
// The trade-off is a higher per-voice peak for those presets, bounded by
// TestSynthPresetTable (sum of amplitudes ≤ 1.5); the channel's -12 dBFS
// default level leaves room for that.
var pianoRefRMS = 0.53 * math.Sqrt((1+0.5*0.5+0.25*0.25+0.12*0.12)/2)

// compilePresets normalizes each preset's amplitudes to pianoRefRMS. It does
// no validation: the table is compile-time data, so TestSynthPresetTable
// checks it (ascending ratios, partial cap, sane envelope) where a malformed
// entry fails a test instead of the process at startup.
//
// For a sum of sines at distinct frequencies the long-run RMS is
// sqrt(Σa²/2) regardless of phase, which holds even for the near-unison pad
// pairs (they are incommensurate), so one closed form covers every preset.
func compilePresets(defs []presetDef) []synthPreset {
	out := make([]synthPreset, len(defs))
	for i, d := range defs {
		sp := synthPreset{
			name: d.name, n: len(d.partials),
			attack: d.attack, decay: d.decay, sustain: d.sustain, release: d.release,
			keyTrack: d.keyTrack,
		}
		var sumSq float64
		for _, p := range d.partials {
			sumSq += p.amp * p.amp
		}
		gain := pianoRefRMS / math.Sqrt(sumSq/2)
		for k, p := range d.partials {
			sp.ratio[k] = p.ratio
			sp.amp[k] = p.amp * gain
			sp.damp[k] = p.damp
		}
		out[i] = sp
	}
	return out
}

// SynthPresetNames lists the PolySynth timbre presets in index order — the
// index is what SetPreset, the "synth.preset" source param, and saved scenes
// use. Returns a fresh slice so callers can't mutate the table. Control plane.
func SynthPresetNames() []string {
	names := make([]string, len(synthPresets))
	for i := range synthPresets {
		names[i] = synthPresets[i].name
	}
	return names
}
