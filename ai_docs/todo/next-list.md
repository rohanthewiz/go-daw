# go-daw — Next list

The project's one living list of follow-ups. Sessions edit this file in place
(`/sess-save` records what each session closed and raised as
`Closed: … Raised: …`) instead of copying a Next section forward, so an item
can only leave the list as a visible edit in git history.

Seeded 2026-11-18 (session `2026-1118-0719-reliability-pass`) by `/next-list seed` from all 19 earlier session docs
(`2026-0729-1413-go-daw-initial-build` … `2026-0811-2014-soundcraft-ui24r-console-restyle`).

## Conventions

- **IDs** (`N-001`…) are permanent and never reused or renumbered.
- **raised** is the session-doc stem (`ai_docs/claude_sessions/<stem>.md`) the
  item first appeared in.
- **Age** is computed by `/next-list` (session docs since `raised`), never
  stored here.
- **value** is the payoff of doing it, not the effort:
  - `high` — something is being worked around today, or a second independent
    consumer has arrived
  - `medium` — it blocks one named thing, or it is a visible defect nobody has
    to route around yet
  - `low` — a gap nobody has bumped into, or contingent on something that does
    not exist
- **Open** is the next build work (code, a defect, a decision). **Validate**
  is the next testing: run, look, hear, measure, or write or repair a test; no
  product change planned unless the check finds a defect. **Roadmap** is
  wanted but later. **Non-goals** is likely never.
- Nothing leaves Open, Validate or Roadmap without a line in another section
  (Closed, Non-goals, or a move between the three).
- Open, Validate and Roadmap each stay in ID order.

**Next ID:** N-063

## Open

Nothing open.

## Validate

Items whose remaining work is purely testing: run, look, hear, measure, or
write or repair a test. No product change is planned unless the check finds a
defect.

- **N-005** · raised `2026-0729-1451-virtual-piano` · value low
  Play the virtual piano live in a browser: mouse/touch glissando, computer
  keys + Z/X octave, space sustain. The session ran only a scratchpad render
  check; later sessions drove notes over HTTP (`2026-0731-0731-soundfont-source`)
  but never the on-screen keys. Since N-001 the keys send over the play
  socket: `2026-1220-2348-n001-play-socket` dispatched synthetic keydown/up
  ("a", Space) in headless Chrome and saw notes and pedal reach the server
  with no POSTs, but nothing was heard and no real mouse, touch or key was
  used.

- **N-009** · raised `2026-0729-1545-web-midi` · value low
  Web MIDI with a physical keyboard: permission prompt, hot-plug, velocity-0
  note-off, CC64 pedal, and `midiPanic()` on unplug mid-chord. Never run on
  hardware. Since raised: the `Vel:` curves (N-002) also shape MIDI velocity.
  Check that soft (v^0.6) and hard (v^1.7) feel right on a real keybed; both
  exponents are judgment calls, never tuned on a controller. Since N-019:
  the keyboard's program buttons should change the piano channel's
  instrument, kit (drums mode) or synth preset; checked only with a faked
  MIDIAccess.

- **N-014** · raised `2026-0729-1927-piano-tutorial` · value low
  Live tutorial play-through in a browser (Start and Listen). Since raised, the
  code under it gained count-in (with toggle and metronome pace) and progress
  persistence (✓ marks, stats line), none of which was run live either.

- **N-049** · raised `2026-1118-0719-reliability-pass` · value medium
  Real-browser pass over the new client behavior. Scripted checks in Chrome
  covered toasts on a failed request, the keyboard piano with a fader
  focused, blur releasing a held key, and meter painting. Not yet seen
  live: the red fault rail and its toast (no fault was triggered), meter
  SSE closing and reopening as the tab hides and shows, a real Cmd-Tab and
  a hardware MIDI key during release-all, the metronome's beat flash after
  the tab sits in the background (the click itself no longer depends on the
  tab: it runs in the engine since N-021), scene overwrite/delete confirms,
  and the take-saved toast after REC.

- **N-050** · raised `2026-1201-1106-synth-presets` · value low
  Hear the N-003 synth presets in the running app. The voicings were set
  from numbers and offline WAV renders, not by ear. Tune any that read wrong.
  Also check in a browser that the strip's Preset select switches live (next
  note changes, sounding notes don't), survives a reload, and recalls with a
  scene.

- **N-055** · raised `2026-1201-1223-n026-n017-crossfader-panel-midi-seek` · value medium
  Hands-on pass over the 2026-12-01 `/work-next-list` run, which was
  checked by tests and headless Chrome only (no audio device, no ears):
  SOLO on real speakers (switch is click-free, the take still has the full
  mix); the SoundFont/MIDI **FX** key by ear; the MIDI seek bar on a real
  song (instruments and volumes right after a seek, Loop toggled mid-song);
  clip LEDs and the top-bar meter with real overs; two real devices (e.g. a
  tablet) staying in step, including the crossfader panel; a VoiceOver pass
  over the new accessible names; and, on an Intel Mac, CPU at idle with the
  reverb on (the denormal flush, N-045).

- **N-056** · raised `2026-1201-1856-n021-engine-beat-clock` · value low
  Hear the engine-side metronome (N-021) on the real device. Spacing is
  pinned to the sample by tests, and tabs, pushes and the flash were driven
  in headless Chrome, but the app never ran with sound. By ear: steady at
  240–300 bpm under load (a SoundFont song playing); a BPM edit mid-beat
  and a 3/4 ↔ 4/4 switch while running; a tap run re-phasing onto the hand;
  the CLICK flash in step with the sound; the click still absent from a
  take; and stop/start with two tabs open. Also (N-059, N-057): with the
  metronome running, a REC take, a lesson Start and the Listen demo all
  begin on a downbeat, and the demo's notes sit on the clicks, still so
  after a BPM edit or tap made mid count-in or mid demo (N-060).

- **N-061** · raised `2026-1220-2348-n001-play-socket` · value low
  Play from a tablet over Wi-Fi (`-addr :8000`) through the play socket
  (N-001). Every path was checked on loopback only: the Go tests and
  headless Chrome (socket used, POST fallback while down, reconnect at
  0.5 s, refusal toast). On the tablet: fast taps and big chords feel
  immediate, and no note sticks. Turn Wi-Fi off mid-chord with the pedal
  down: the notes and pedal should stop within ~10 s (5 s pings + 5 s
  pong timeout), with "play socket ended with keys down" in the server
  log. Turn Wi-Fi back on: the socket reconnects and notes go by socket
  again.

- **N-062** · raised `2026-1221-0013-n013-lesson-takes` · value low
  Record real lesson passes with Rec lit (N-013) in the running app, with
  sound. The UI harness has no audio device, so every take checked was 0 s
  of silence. By ear: the WAV starts before the first note and keeps the
  last note's ring-out (tail = last step's beats + 1.2 s). Load the `.mid`
  on a MIDI-player channel and hear the same pass on the same instrument,
  pedal included, in drums mode with a kit too. Open the `.mid` in a DAW:
  bars at the count-in tempo in 4/4, 3/4 and 6/8, starting near a
  downbeat. Press REC mid-pass and get both files.

## Roadmap

Wanted but deferred. Seeded from the items session docs filed under
"Deferred / future ideas" (and the `.cats-todo` note calling the MIDI ones
"closer to a full session than a quick win").

- **N-006** · raised `2026-0729-1545-web-midi` · value low
  Native Go MIDI input (`gitlab.com/gomidi/midi/v2` + `rtmididrv`) for
  headless / lowest-latency play: `midiin` package, device-select API + rescan,
  persist the device.

- **N-007** · raised `2026-0729-1545-web-midi` · value low
  Pitch bend / mod wheel: new event kinds + per-voice pitch multiplier in
  `Read`.

- **N-008** · raised `2026-0729-1545-web-midi` · value low
  Multi-timbral routing (MIDI ch N → mixer ch N). The JS handler ignores the
  channel nibble; trivial once N-006 lands, also doable in JS.

- **N-010** · raised `2026-0729-1927-piano-tutorial` · value low
  Timing-scored lessons: score rhythm against each step's `Ms`.

- **N-011** · raised `2026-0729-1927-piano-tutorial` · value low
  Left-hand / two-hand lessons; the checker already supports arbitrary note
  sets per step.

- **N-012** · raised `2026-0729-1927-piano-tutorial` · value low
  Lesson unlock ordering. The rest of the original "per-user progress
  persistence" item shipped in `1603309` (`store/progress.go`).

## Non-goals

- **N-034** · declined `2026-0808-1332-getting-started-tour` — Tour steps that
  *demonstrate* by changing audio state (e.g. starting the click). A tour that
  changes state behind the reader's back is a worse default than one that
  invites them to press the button; `5218fc3` went the other way (asks the
  reader to act, then ticks).
- **N-035** · declined `2026-0811-2014-soundcraft-ui24r-console-restyle` — A
  canvas-painted console like the Ui24R's. DOM keeps server rendering, the
  tour's selector targeting, and keyboard/AT support.
- **N-036** · declined `2026-0811-2014-soundcraft-ui24r-console-restyle` —
  Embedding Soundcraft's fonts or art; they are theirs.
- **N-016** · declined `2026-1201-1134-n053-n043-n051-n016-module-ids-readme` — Sostenuto (CC66) and soft pedal (CC67).
  The item named itself a Non-goals candidate ("if ever wanted"), nobody has
  asked, and meltysynth has no CC66, so sostenuto would mean our own voice
  tracking in both synths for a pedal the virtual piano can't send.
- **N-023** · declined `2026-1201-1901-n023-countin-split-declined` — Split the tutorial count-in toggle so
  Listen always counts in and only Start obeys it. The toggle's tooltip
  promises "a lesson or demo", and clicks before a demo after unchecking it
  would read as the setting not taking. Recorded in the `countIn()` comment.
  (A third reason at the time, that Listen's count-in ran at the metronome
  tempo but the demo did not, was raised as N-058 and fixed.)

## Closed

Closures before this file existed live in the session docs' bodies.

- **N-013** · raised `2026-0729-1927-piano-tutorial` · closed 2026-12-21, 2026-1221-0013-n013-lesson-takes
  Taken from Roadmap. A Rec key on the tutorial panel records each pass,
  from arming to a tail after the last step: the mix through the REC
  recorder (`lesson-<slug>-<stamp>.wav`) and the notes and pedal, captured
  server-side in `applyNote`/`applyPedal`, as a `.mid` beside it in the
  count-in's tempo and meter; `recordings/` is now a MIDI root. No scene
  per pass (a pass isn't a mix). Empty passes are deleted; with REC
  already running a take is refused. Tests in `record/notelog_test.go`,
  `web/lessontake_test.go` and a parser round trip in `audio/source`;
  headless Chrome ran a full pass, an empty one and the REC refusal.
  Hearing a real take is N-062.
- **N-001** · raised `2026-0729-1451-virtual-piano` · closed 2026-12-20, 2026-1220-2348-n001-play-socket
  Taken from Roadmap. Each tab with a piano opens `/ws/play` and sends
  note and pedal events as JSON frames, falling back to the per-note POST
  while the socket connects or reconnects; both paths share
  `applyNote`/`applyPedal`. The server releases a socket's held notes and
  pedal when it ends (pings every 5 s). Loopback, send to push: POST
  median 0.4 ms / p90 1.6 ms, socket ≤ 0.1 ms / 0.9 ms. Tests in
  `web/play_test.go`; headless Chrome checked the socket path, fallback,
  reconnect and refusal toast. The tablet run is N-061.
- **N-027** · raised `2026-0808-1332-getting-started-tour` · closed 2026-12-01, 2026-1201-2333-n027-tour-whats-new
  The premise had not arrived (same 7 sections, 34 steps as at raising;
  N-028's picker already re-runs a section), and the user chose to build a
  what's-new run instead. `tour.seen` now holds a catalog version ("1" =
  the original tour, so stored values carry over); steps tagged `Since`
  open the tour once for a returning reader on just those steps, scoped
  count/dots/Done, "· new" in the section picker. Tests:
  `TestNewSectionsAreTagged`, `TestVersion`, `TestTourSeenSetting`;
  headless against a scratch v2 catalog.
- **N-060** · raised `2026-1201-1933-n059-n057-countin-on-metronome-grid` · closed 2026-12-01, 2026-1201-2319-n060-countin-follows-engine-grid
  Count-in and demo events are keyed to engine beat indexes on a beat
  clock that each meter frame re-anchors (`beatSchedule`, one timer aimed
  at the earliest pending event), not fixed timers planned at the press.
  A tempo edit or tap re-phase moves pending events with the engine; a
  meter change moves the count-in's start to the new meter's next bar
  line (later only); a stop or restart detaches the clock and the rest
  plays out on the last grid. Headless Chrome against a fake engine: REC
  starts on a bar line within 4 ms through each change; a 15-step demo
  stays within 5 ms of the beats through two tempo changes.
- **N-059** · raised `2026-1201-1907-n058-tutorial-demo-in-beats` · closed 2026-12-01, 2026-1201-1933-n059-n057-countin-on-metronome-grid
  While the metronome runs, the tutorial count-in ends on one of its bar
  lines: the first at least half a bar from the press (the old one-bar
  count-in snapped to the nearest bar line, ½–1½ bars), projected from the
  latest meter frame (`next`, `pos`, `per`, plus a new `bpm`, the engine's
  clamped tempo). The Listen demo then starts on a downbeat at the engine's
  beat length, so its whole-beat steps land on the clicks. Shared
  `countInPlan`/`runCountIn` with REC; metronome off or no frame within
  500 ms keeps the old one bar from the press. Test:
  `TestMetroFrameCarriesTempo`. Headless Chrome against a fake engine:
  starts within 9 ms of a bar line, demo notes within 7 ms of a beat.
- **N-057** · raised `2026-1201-1856-n021-engine-beat-clock` · closed 2026-12-01, 2026-1201-1933-n059-n057-countin-on-metronome-grid
  Same change as N-059: the REC count-in uses the shared plan, so with the
  metronome running the take starts on a bar line. Stopping the metronome
  mid count-in has the browser click the remaining beats on the same grid.
- **N-046** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1924-n046-polysynth-phasor
  Each partial is a phasor rotated by a fixed step per sample (one complex
  multiply) instead of a `math.Sin`; works for inharmonic ratios, so no
  wavetables. Step cos/sin latched at note-on. No renormalization: `Read`
  reseeds each phasor from the phase accumulator with one `Sincos` per
  block and advances phase by inc·frames rendered, so drift never spans
  more than a block. `BenchmarkPolySynthFullPool`: ~220 → ~42 µs per
  256-frame block (4.2% → 0.79% rt, M3). Test:
  `TestPolySynthPhasorMatchesExactSine` (40 s pad hold, block sizes
  1…4096, vs direct `math.Sin`; mutation-checked); piano tone test still
  matches to 1e-6.
- **N-031** · raised `2026-0811-2014-soundcraft-ui24r-console-restyle` · closed 2026-12-01, 2026-1201-1919-n031-plugin-module-family
  Built ahead of a consumer, as the user chose after the premise check
  showed none of the five modules wants one. Optional
  `module.FamilyMember` (`Family() module.Family`), not part of
  `AudioModule`. Families: effects (blue, default), dynamics, eq, input,
  pan. The strip renders `data-fam` on the insert, and each
  `.mod[data-fam]` joins its section's `--fam` rule, so modules name a
  family, never a colour. Unknown names fall back to blue and are logged
  once at plugin load. Tests: `TestFamilyOf`, `TestModuleFamilyAttr`,
  `TestModuleFamiliesStyled` (compiled CSS vs section colour; all
  mutation-checked). Headless Chrome: each family's insert matches its
  section.
- **N-058** · raised `2026-1201-1901-n023-countin-split-declined` · closed 2026-12-01, 2026-1201-1907-n058-tutorial-demo-in-beats
  Lesson steps carry `beats` (float64) instead of `ms`: melody quarters 1,
  held notes 2, chords 2 with a 4-beat closing chord (were 900/1200 ms).
  The Listen demo multiplies by the beat interval its count-in clicked,
  which `countIn()` now passes to `done()` on both paths, so the demo keeps
  the count-in's pace and follows the metronome BPM; a BPM edit mid
  count-in doesn't change it. Early release capped at half a step. Test:
  `TestStepLengthsInBeats` (mutation-checked). Headless Chrome: at 200, 90
  and 240 BPM, steps land a beat (or two for chords) apart right after a
  one-bar count-in.
- **N-021** · raised `2026-0731-1301-metronome-count-in` · closed 2026-12-01, 2026-1201-1856-n021-engine-beat-clock
  The beat clock moved into the engine (`audio/metronome.go`): the callback
  counts samples to the next beat and starts each click on its exact frame,
  mid-block, keeping the fractional beat length so nothing drifts. Tempo
  edits keep the beat's phase; tap tempo re-phases. New `POST
  /api/metronome` takes partial updates (`on`/`bpm`/`beats`/`rephase`),
  serialized by `metroMu` and pushed to every tab as `t:"metro"` ctl events;
  meter frames carry `{beat,pos,per,next}` so tabs aim the CLICK flash and
  heal a missed on/off. One console-wide metronome now: it survives a
  reload and runs with no tab open. Saved tempo/meter load into the engine
  at startup and the page renders from it. Count-ins still use
  `/api/click`. Tests: `TestMetronomeSpacingIsSampleExact` (mutation-checked),
  tempo change, rephase, stop/restart, pos, clamps, race; `TestMetroChanges`,
  `TestInitMetronome`, `TestMetroKeyRendersEngineState`. Headless Chrome:
  two tabs in step, concurrent edits both stick, flash timing within ~3 ms.
- **N-039** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1835-n039-network-exposure
  Decided by the user: loopback by default, all three file sources
  folder-only. `httpAddr` defaults to `127.0.0.1:8000` (and in the tracked
  `config.json`); `-addr :8000` opens the LAN, with a startup warning.
  `mixer.SourceDirs`, checked in `SetChannelSource` before any loader runs
  and set by `audio.NewEngine`: WAVs from `samples/` (new `samplesDir`) and
  `recordings/`, banks from `soundbanks/`, songs from `midifiles/`. Lexical
  Abs+Rel containment; symlinks inside a folder are followed. The WAV text
  box became a select over those folders. Added: a loopback-Host check
  while bound to loopback (blocks DNS rebinding, which passes the
  same-origin check). Old scenes naming a WAV elsewhere recall silent with
  a warning. Tests: `TestWithin`, `TestSetChannelSourceConfinesPaths`,
  `TestSceneRecallOutsideFolderWarns`, `TestBindsLoopbackOnly`,
  `TestIsLoopbackHost`, `TestListWavFiles`, `TestWavSelect`,
  `TestWavOptions`. curl against ui_server: spoofed Host 403, traversal and
  `/etc/passwd` 400; headless Chrome: choosing wav installs the first file.
- **N-017** · raised `2026-0731-0835-midi-playback` · closed 2026-12-01, 2026-1201-1223-n026-n017-crossfader-panel-midi-seek
  The player now parses .mid itself (`audio/source/smf.go`: format 0/1,
  running status, tempo map, exact integer tick→frame timing) and sequences
  it (no more `MidiFileSequencer`): `Seek` (ring event with the target
  frame; chases program/CC/bend/pressure up to it, block-aligned; parks the
  playhead when stopped), loop read at the song's end so toggles apply
  mid-song, position = song position. Strip gets a seek bar (posts one seek
  on release; meter frames held off briefly). meltysynth still synthesizes.
  Tests: `TestParseSMF`, `TestParseSMFMatchesMeltysynthLength`, `TestChase`,
  `TestMidiPlayerSeek`, updated `TestMidiPlayerLoopToggleMidSong`, and
  `TestSequencerMatchesMeltysynth` (sample-exact vs meltysynth over the
  demo song once its truncated block clock is replicated; otherwise ours is
  on time where it is a block late for 145 of 371 messages). No allocs on
  Read (seek included); -race clean. Headless: seek bar renders, previews,
  posts `seek`; the harness has no audio callback, so the move itself is
  covered by the Go tests.
- **N-026** · raised `2026-0731-1747-bass-xpander-cross-fader-plugins` · closed 2026-12-01, 2026-1201-1223-n026-n017-crossfader-panel-midi-seek
  `CrossfaderPanel` (between console and piano, only while a cross_fader
  exists): a wide DJ-style fader for the shared position, with A/B ends
  listing the channels on each side by their Side param. It carries the
  first instance's data attributes, so sendParam posts it and pushes move
  it; `applyCtl` now updates every control for a param, and new
  `mirrorControl` moves same-tab twins (the echo is skipped by key). The
  strip's module slider stays. `aria-valuetext` "60% toward B".
  `TestCrossfaderPanel`; headless with the real plugin: drag reaches the
  server and both strips, strip drag mirrors to the panel, another tab's
  change follows, Side moves names between ends; screenshot checked.
- **N-033** · raised `2026-0811-2014-soundcraft-ui24r-console-restyle` · closed 2026-12-01, 2026-1201-1212-n022-n033-lesson-stats-solo-bus
  AFL solo, as a "solo bus" on a desk: `Channel.Solo` sends a channel's
  post-fader output to `mixer.SoloBus` (own safety limiter); while any solo
  is on, the engine's monitor output (after the recorder tap, where the
  click goes) plays the solo bus instead of the master, crossfaded over a
  block. Mix, meters and takes are unchanged. SOLO keys beside MUTE, a lit
  transport SOLO key that clears all, pushes to other tabs, scenes save it
  (`ChannelState.Solo`, omitempty). Tests: `TestSoloChangesMonitorNotMix`,
  `TestSoloCrossfadeHasNoStep` (engine, no device), `TestSceneSolo`;
  headless: keys, indicator, clear-all, push, reload and scene recall.
  Hearing it on real speakers falls under N-049/N-050-style checks.
- **N-022** · raised `2026-0731-1316-tap-tempo-tutorial-progress` · closed 2026-12-01, 2026-1201-1212-n022-n033-lesson-stats-solo-bus
  New `#tut-stats` line beside the step counter shows the lesson's record
  (best, last, passes) idle and while playing; the counter turns amber
  (`data-pace=over`) once the run has more misses than the best; a finished
  run reads "first pass", "new best (was …)", "matched your best" or
  "best still … · last time …". The idle message no longer repeats the
  record (`progressNote` removed, superseded). Tour text updated. Headless:
  three runs of lesson 1 driven by key events (flawless, 2 misses,
  flawless) gave first pass / over-pace then "best still flawless" /
  "matched your best".
- **N-019** · raised `2026-0731-0842-drum-kit-selector` · closed 2026-12-01, 2026-1201-1206-n015-n020-n018-n019-soundfont-fx-presets-drum-labels-midi-pc
  `onMIDIMessage` handles program change (0xC0, omni): `programChange` picks
  the select that owns program on the piano's channel (sfont kit in drums
  mode, sfont instrument otherwise, synth preset), sets it and fires its
  change event, so the existing post/push path runs; programs the select
  doesn't offer are ignored. Headless with a fake MIDIAccess (`--preload`):
  PC 40 sets the SoundFont instrument, PC 25 the kit in drums mode, PC 5 the
  synth preset (server state confirms each); kit 3 and preset 40 ignored;
  notes still play. A real keyboard check stays with N-009.
- **N-018** · raised `2026-0731-0842-drum-kit-selector` · closed 2026-12-01, 2026-1201-1206-n015-n020-n018-n019-soundfont-fx-presets-drum-labels-midi-pc
  In drums mode (the piano's channel a SoundFont with Drums on) each key
  shows its percussion role (`.drum-label`) from the GM/GS map
  (`gmDrumNotes`, 27-87), rendered as JSON on `#piano-keys` and re-applied
  on octave, piano-channel and Drums changes (pushed ones too). One map for
  all kits: GS kits keep the roles, and bank-derived names proved unusable
  (instrument groups, sample names like "Sine-750Hz"). `TestDrumNotes`;
  headless: no labels until Drums is on for the piano's channel, then 25;
  at C2 key 0 is Kick and key 6 HH Closed; screenshot checked.
- **N-020** · raised `2026-0731-1243-bank-drum-kit-names` · closed 2026-12-01, 2026-1201-1206-n015-n020-n018-n019-soundfont-fx-presets-drum-labels-midi-pc
  `source.BankPresets(path, bank)` generalizes the kit lister (`BankDrumKits`
  and new `BankMelodicPresets` wrap it); the sfont instrument select is built
  by `programOptions` from the bank's bank-0 presets under the bank's own
  names, falling back to the GM table with no bank; the shared `withCurrent`
  keeps a missing current program as a placeholder. Tests: `TestProgramOptions`,
  `TestWithCurrent`; headless: channel 4 (GeneralUser) lists "0 · Grand
  Piano" … "127 · Gun Shot", channel 1 keeps the GM names.
- **N-015** · raised `2026-0731-0731-soundfont-source` · closed 2026-12-01, 2026-1201-1206-n015-n020-n018-n019-soundfont-fx-presets-drum-labels-midi-pc
  An **FX** toggle (`sfont.fx`, and `midi.fx` on the song player, which
  has the same doubling) flips meltysynth's `EnableReverbAndChorus` live
  through each source's ring; the synth is always built with the effect
  buffers, so the flag is safe to flip. On by default; scenes save
  `SourceState.FXOff` (zero value = on, so old scenes are unchanged); bank
  and song rebuilds carry it (the song rebuild now carries Loop too).
  Tests: `TestBankFXToggle` (late tail energy far lower with FX off),
  `TestMidiPlayerFXToggle`, `TestSceneRoundTripBankFX`; headless: the
  toggle renders on the SoundFont channel and turns FX off in /api/state.
- **N-028** · raised `2026-0808-1332-getting-started-tour` · closed 2026-12-01, 2026-1201-1158-n029-n030-n028-clip-leds-topbar-meter-tour-sections
  The balloon's gold section label is now a `<select>` styled as that label
  (`field-sizing: content`, gold caret), filled from the loaded steps in
  tour order; picking a section jumps to its first step (skipping a hidden
  target forward, as Next does). Headless: 7 sections listed; Piano,
  Transport and Buses jump to steps 26, 3 and 24 with the right titles, and
  Next continues from there.
- **N-030** · raised `2026-0811-2014-soundcraft-ui24r-console-restyle` · closed 2026-12-01, 2026-1201-1158-n029-n030-n028-clip-leds-topbar-meter-tour-sections
  Sticky transport bar gains a two-row (L/R) master meter on the strip
  meters' scale, with a clip lamp latched with the master's, and an HH:MM
  clock re-armed on the minute. Headless: rows paint from injected master
  levels, the lamp clears with the master LED, the clock shows local time.
- **N-029** · raised `2026-0811-2014-soundcraft-ui24r-console-restyle` · closed 2026-12-01, 2026-1201-1158-n029-n030-n028-clip-leds-topbar-meter-tour-sections
  Latched in the meter, as the item's premise note said: `Meter` counts
  blocks at full scale (`Clips()`, judged before the peak's decay merge),
  meter frames carry `clips`/`grpClips`/`masterClips`, and app.js latches
  a meter's new clip LED (its top segment, a button: click or Enter clears;
  clicking the meter clears too) when a count grows past the first frame's
  baseline. `TestMeterCountsClips`; headless with injected frames
  (`shot.mjs --fake-sse`): baseline no latch, growth latches, no-growth
  stays, clearing one leaves the others.
- **N-054** · raised `2026-1201-1152-n045-n052-n044-n054-dsp-rate-denormals-a11y-sliders` · closed 2026-12-01, 2026-1201-1152-n045-n052-n044-n054-dsp-rate-denormals-a11y-sliders
  Log sliders render their exact fractional position (`logPos` returns
  float64; `logAttrs` with `step="any"`), module linear sliders use
  `step="any"` instead of a 1% step, and the freq readout switches to kHz
  at what prints as 1000 (Go and JS). Headless: all 272 sliders read back
  the same value text after a no-op input (was 41 mismatches); real arrow
  keys (new `shot.mjs --key`) move a log slider 1% per press.
- **N-044** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1152-n045-n052-n044-n054-dsp-rate-denormals-a11y-sliders
  Every slider, fader and section toggle has an `aria-label` naming where it
  is and what it sets (`ariaName`: "Channel 3 EQ mid frequency", "Group 2
  fader", "Channel 1 gate"), and sliders carry `aria-valuetext` (readout +
  unit, pan spelled out; module units via `data-unit`), kept current by
  `updateReadout`/`fmtValueText`. MUTE, REC and CLICK carry `aria-pressed`
  (server `pressedAttrs`, client `setPressed`). Space on a focused
  button/checkbox/summary presses it instead of the pedal. Tests:
  `TestAccessibleNames`, `TestValueText`; headless: 272 sliders all named,
  JS value text equals the server's on all 166 exactly-positioned ones, Space
  pedals from a slider but not from MUTE or a toggle. Found N-054.
- **N-052** · raised `2026-1201-1117-n032-n024-n040-ui-harness-countin-rweb` · closed 2026-12-01, 2026-1201-1152-n045-n052-n044-n054-dsp-rate-denormals-a11y-sliders
  The `.src-*` rows are flex items of `.src-row`, and their automatic
  min-width (min-content, which counts the range input's ~129px intrinsic
  width) held them at 215px in a 158px row. `min-width 0` on them. Checked
  in headless Chrome: no control in any strip ends past its strip edge, and
  the osc/synth readouts (hidden off the edge before) now show.
- **N-045** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1152-n045-n052-n044-n054-dsp-rate-denormals-a11y-sliders
  Gate detector coefficients are c^(48000/fs) of the tuned 48 kHz values
  (same time constants at any rate, bit-identical at 48 kHz); the recorder
  ring is sized by time (`ringSlackSeconds` 2.5, still 1<<18 at 44.1/48
  kHz). New `dsp.FlushDenormal`(`32`) snaps state under ~-300 dB to 0 in
  comb lp/buffer, allpass buffer, biquad z (per block), gate and compressor
  release envelopes, and the builtin delay line. Plugin internals (flanger,
  bass_xpander) untouched; plugins rebuilt. Tests: `TestGateDetectorFollowsSampleRate`,
  `TestRecursiveStateFlushesToZero` (fails without the comb flush: ~2e-31
  left after 10 s), `TestRingSizedByTime`.
- **N-041** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1141-n047-n048-n041-level-bankcache-recorder-gaps
  Dropped blocks are written as silence where they fell instead of spliced
  out: `f32Ring` records each dropped span (consecutive drops merge) and
  publishes a gap marker before the next accepted samples; `Pop` returns
  the silence at that point, and a span still open at stop is written as a
  trailing gap. Duration counts the silence. A full 64-marker queue falls
  back to splicing (counted). Tests: `TestRingGapsBecomeSilence`,
  `TestRecorderKeepsTimelineThroughDrops` (bursts into a tiny ring; every
  block at its own offset as itself or silence; fails if markers are
  ignored), all under -race.
- **N-048** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1141-n047-n048-n041-level-bankcache-recorder-gaps
  `bankCache` holds `weak.Pointer`s: each source's meltysynth Synthesizer
  is the strong reference, so a bank stays shared while any channel plays it
  and is freed by the GC once none does (`runtime.AddCleanup` drops the
  entry). No refcounting in the swap paths; page renders only ask about
  banks in use. `TestBankCacheReleasesUnusedBanks` (fails if the cache pins
  banks). Code in `28610ce`.
- **N-047** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1141-n047-n048-n041-level-bankcache-recorder-gaps
  `SourceState.LevelSet` (flag, not a pointer, so callers passing only
  `LevelDB` and old scenes keep their meaning); `captureSource` sets it and
  `SetChannelSource` uses the type default only when no level was given.
  `TestSceneRoundTripZeroDBLevel` (JSON round trip at 0 dBFS for osc and
  synth, plus default/clamp/explicit cases) fails without the flag.
- **N-051** · raised `2026-1201-1106-synth-presets` · closed 2026-12-01, 2026-1201-1134-n053-n043-n051-n016-module-ids-readme
  README "Sources per channel" now lists all six Src choices (live, WAV,
  oscillator, additive synth, SoundFont with drum kits, MIDI song player);
  the Web UI bullet mentions multi-tab sync (N-042).
- **N-043** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1134-n053-n043-n051-n016-module-ids-readme
  Each insert gets a process-wide, never-reused instance ID kept parallel to
  the chain (`insertChain.ids`; `AddModule` returns it, `SetModules` issues
  fresh ones). Pages render `data-mid`; app.js sends `mid` on module
  param/remove and pushes address inserts by it. A gone ID is a 409
  (`ErrModuleGone`); `index` still works for scripts. Tests:
  `TestModuleIDsSurviveChainEdits`, `TestConcurrentAddModuleIDsUnique` (-race).
  Headless two-window check: a stale tab's slider reached the right module
  after a removal shifted it, its stale remove was refused.
- **N-053** · raised `2026-1201-1128-n025-n042-n004-sse-state-push` · closed 2026-12-01, 2026-1201-1134-n053-n043-n051-n016-module-ids-readme
  New `Console.SetModuleDefaults` (`mixer/modules.go`) replaces the
  default loop in `moduleAddHandler`: a param the new instance already reads
  exactly as an existing instance of its type is left alone (inferred
  sharing; the module API has no flag). `TestSetModuleDefaultsKeepsSharedParams`
  (fails with the old loop); live on `ui_server` with the real plugin: a
  second cross_fader keeps position 0.7, its own side gets the default.
- **N-025** · raised `2026-0731-1747-bass-xpander-cross-fader-plugins` · closed 2026-12-01, 2026-1201-1128-n025-n042-n004-sse-state-push
  New `web/push.go`: every applied control change is broadcast as an SSE
  `ctl` event (tagged with the sender's `X-Tab-Id`). A module param set reads
  every same-type instance before and after, so cross_fader's shared
  `position` moves the slider on each channel, in the same tab too. Checked
  in headless Chrome across two windows; `TestModuleParamChangesFindsLinkedInstances`.
- **N-042** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1128-n025-n042-n004-sse-state-push
  Mutes, toggles, sliders, bus and preset/program/kit selects follow in every
  tab (`applyCtl`, no re-post); the sender skips only its own echo. Refused
  mutes and toggles roll back. Source/module/scene-recall changes send
  `stale` (toast: reload); scene save/delete refetch the list in place. A
  `gen` counter in `ctl`/`stale` and meter frames tells a tab it missed
  changes (hidden, queue overflow) and asks for a reload. All checked in
  headless Chrome, including a simulated hidden period.
- **N-004** · raised `2026-0729-1451-virtual-piano` · closed 2026-12-01, 2026-1201-1128-n025-n042-n004-sse-state-push
  `note` SSE events light keys held in other tabs (violet `data-remote`,
  separate from this tab's `data-on`; per-tab holder sets so two tabs holding
  one key keep it lit until both release; cleared when the stream drops).
  Remote notes never reach the tutorial checker. Checked in headless Chrome.
- **N-040** · raised `2026-1118-0719-reliability-pass` · closed 2026-12-01, 2026-1201-1117-n032-n024-n040-ui-harness-countin-rweb
  Premise stale upstream: rweb v0.5.0 (already tagged) recovers per
  connection and refuses an over-cap Content-Length before any handler,
  without allocating. go-daw bumped v0.1.26 → v0.5.0, caps bodies at 64 KB
  (`maxRequestBody`), and `decodeBody` checks `BodyErr()`. Plugins rebuilt
  (`plugin_smoke` OK). Probed on `ui_server`: a 10^14 Content-Length, a
  100 KB body and a 100 KB chunked body each get 413 with the server still up;
  SSE meters still flow.
- **N-024** · raised `2026-0731-1735-countin-metro-bpm` · closed 2026-12-01, 2026-1201-1117-n032-n024-n040-ui-harness-countin-rweb
  `countIn(done)` counts one bar of `#metro-beats` via new
  `metroBeatsPerBar()` (shared with the record count-in); tooltip and tour
  tip say "one bar". Checked in headless Chrome (`ui_shot`): 3/4, 6/8, 2/4
  give 3, 6, 2 clicks with one accent; toggle off gives none.
- **N-032** · raised `2026-0811-2014-soundcraft-ui24r-console-restyle` · closed 2026-12-01, 2026-1201-1117-n032-n024-n040-ui-harness-countin-rweb
  `arch_test_scripts/ui_server` serves the real UI over a console whose
  engine is never started (no sound, no mic; scratch DB and takes dir), and
  `arch_test_scripts/ui_shot/shot.sh` + `shot.mjs` drive headless Chrome over
  CDP (no npm deps). CDP waits for DOMContentLoaded, not load, so the SSE hang
  is gone without stripping app.js: shots show the real client, and `--eval`
  runs scripted checks. Run end to end; it found N-052.
- **N-003** · raised `2026-0729-1451-virtual-piano` · closed 2026-12-01, 2026-1201-1106-synth-presets
  Eight additive timbre presets for `PolySynth` (piano, e.piano, organ, pad,
  pluck, bell, flute, reed; `audio/source/synthpresets.go`), equal-RMS
  normalized, per-partial damping, sustain stage, Nyquist cut. Live `Preset`
  select in the synth strip row (`synth.preset` source-param), latched per
  note-on, saved in scenes as `SourceState.Preset`. Piano (index 0) is pinned
  to the original tone by test.
- **N-002** · raised `2026-0729-1451-virtual-piano` · closed 2026-12-01, 2026-1201-1052-velocity-curve
  A `Vel:` select in the piano header (linear / soft v^0.6 / hard v^1.7 /
  fixed 0.8) shapes strike height and MIDI velocity in the browser, saved per
  browser in localStorage `vel-curve`.
- **N-037** · raised `2026-0731-1716-metronome-bpm-persist` · closed 2026-11-18, 2026-1118-0719-reliability-pass
  Persist metronome beats-per-bar (`metro.beats` setting, server-rendered
  select). Done in `c18857b`, a commit with no session doc; found during the
  seed rebuild.
- **N-038** · raised `2026-0731-1418-shift-click-record` · closed 2026-11-18, 2026-1118-0719-reliability-pass
  Pre-existing `unusedparams` lint at `controls.go:88` (noted in four docs).
  Fixed in `8c0b103`: `readoutText()` now uses its `param` argument.
