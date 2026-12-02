# Session: PolySynth phasor oscillators (N-046)

- **Session ID**: `bf143ac1-3412-4c43-a90e-d73e23e07403`
- **Date**: 2026-12-01 19:24
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1919-n031-plugin-module-family.md`

## What was asked

Next-list item **N-046**: `PolySynth` spent one `math.Sin` per partial per
voice per sample, up to eight partials since the N-003 presets (pad,
pluck). That was ~214 µs per 256-frame block at 16 voices, ~4% of the
block on an M3. Chebyshev recursion can't handle bell's inharmonic modes
or the pad's detuned pairs. The item suggested a per-partial phasor
rotation or per-preset wavetables.

## Baseline

`BenchmarkPolySynthFullPool` (16 pad voices held, 8 partials, 48 kHz,
256-frame blocks): **~220 µs/op, ~4.2% rt** (three runs: 222/220/226 µs).

## Design

**Phasor rotation, not wavetables.** Each partial keeps a unit vector
(cos θ, sin θ) and rotates it by a fixed ω = 2π·inc per sample:

    sin(θ+ω) = sin θ·cos ω + cos θ·sin ω
    cos(θ+ω) = cos θ·cos ω − sin θ·sin ω

That is one complex multiply (4 mul, 2 add). It works for any ratio, so
inharmonic partials need no special case. Wavetables would only cover the
harmonic presets, need tables built per preset, and add interpolation
error.

**Reseed per block instead of renormalizing.** A rotation recurrence
drifts by about 1 ulp per step, in both magnitude and angle. The item
suggested periodic renormalization. Instead, the existing phase
accumulator stays the source of truth:

- At the start of each voice's block, `Read` reseeds `(ps, pc)` with one
  exact `math.Sincos(2π·phase[k])` per partial.
- At the end of the block it advances `phase[k] += inc[k]·rendered` and
  wraps it with `Floor`. `rendered` is the number of frames the voice
  actually produced, which is fewer than the block if the voice parks.

So drift can never span more than one block, however long a note is held,
and the trig cost is 1/256 of before. Reseeding also initializes a fresh
voice's phasor, since a zero vector would be silent.

`rotC`/`rotS` (cos ω, sin ω) are latched in `noteOnVoice` next to `inc`,
because `inc` only changes at note-on.

## Changes

- `audio/source/polysynth.go`
  - `voice` gains `pc, ps` (running cos/sin, valid within a block) and
    `rotC, rotS` (step rotation). A comment block gives the identities
    and the reasons for choosing a phasor and reseeding.
  - `noteOnVoice`: `v.rotS[k], v.rotC[k] = math.Sincos(2π·inc[k])`.
  - `Read`: reseed loop before the sample loop, rotation in the partial
    loop (replacing `math.Sin` and the per-sample phase add-and-wrap),
    `rendered = i` on park, and the phase advance after the sample loop.
- `audio/source/synthpresets.go`: the `synthMaxPartials` comment now
  describes the oscillator cost and the new benchmark figure, instead of
  "6M sin/s".
- `audio/source/synthpresets_test.go`: new
  `TestPolySynthPhasorMatchesExactSine`.

## Result

`BenchmarkPolySynthFullPool`: **~42 µs/op, ~0.79% rt**, 5.2× faster
(42.3/41.9/42.2 µs, then 43.3/42.3/42.6 µs after the final edits).

## Tests

- New `TestPolySynthPhasorMatchesExactSine`: holds a pad note for 40 s,
  reading blocks in a cycle of 1, 7, 256, 333 and 4096 frames. From 10 s
  on, it compares every sample to a direct `math.Sin` sum whose phases are
  `frac(inc·t)`, computed from the frame count, at a 1e-6 tolerance.
  - The pad was chosen for its detuned (inharmonic) pairs and its sustain
    level.
  - Lesson learned: the decay `env = s + (env−s)·c` never reaches sustain
    exactly. It stalls about 5000 ulp above 0.8 (≈5.8e-13), where
    `(env−s)·c` rounds back to the same gap, because c = 1 − 9.6e-5. The
    test therefore latches that settled level at 10 s, asserts it is
    within 1e-9 of sustain, and fails if it moves afterwards.
  - Mutation-checked: advancing phase by `rendered+1` fails at t=10.0 s.
- `TestPianoPresetMatchesOriginalTone` (the original shared-phase
  algorithm, 1e-6) still passes, as do the no-alloc tests for every
  preset.
- `go vet ./...` is clean and `go test ./...` passes. The `gofmt -l`
  hits (`dsp/dynamics.go`, `dsp/gate.go`, `dsp/reverb.go`,
  `arch_test_scripts/genmidi`) were there before this session and were
  not touched.

## Commits

- `244d097` Replace PolySynth's per-sample math.Sin with phasor rotation
  (N-046)
- Session doc + next-list close (this commit)

## Next

Closed: N-046. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
