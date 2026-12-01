# Session: SoundFont FX key, bank instrument names, drum key labels, MIDI program change (N-015, N-020, N-018, N-019)

- **Session ID**: `17ab68de-4ae1-449a-81c6-8465fc6c52d4`
- **Date**: 2026-12-01 12:06
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1158-n029-n030-n028-clip-leds-topbar-meter-tour-sections.md`

## What was asked

This is the seventh batch of the `/work-next-list` run. It covers four
SoundFont and MIDI items from the July sessions:

- **N-015**: a toggle for the bank's reverb and chorus.
- **N-020**: build the instrument list from the bank's presets.
- **N-018**: drum labels on the piano keys.
- **N-019**: MIDI program change passthrough.

## What was built

### N-015: FX key (`3ffc013`)

- **Synths** (`audio/source/soundfont.go`, `midiplayer.go`):
  - `SFSynth.SetFX`/`FX` work through a new `evFX` ring event.
    `MidiPlayer.SetFX`/`FX` work through `midiEvFXOff`/`midiEvFXOn`.
  - The audio thread sets meltysynth's exported
    `Synthesizer.EnableReverbAndChorus`. Display state lives in an
    `fxOff` atomic, whose zero value means on.
- **Scenes** (`mixer/state.go`): `SourceState.FXOff` is captured for sfont
  and midi and applied at install.
- **Handler**: `web/handlers.go` accepts `sfont.fx` and `midi.fx`.
- **Strip**: `web/ui/channelstrip.go` adds an FX toggle to the sfont and midi
  rows. Its accessible name is "... reverb and chorus", via `ariaWords`.
- **Rebuilds** (`app.js`): the sfont bank switch carries `fxOff`. The midi
  bank/song switch carries `fxOff` and `loop`. It used to drop Loop.

### N-020: bank instrument names (`73de288`)

- `source.BankPresets(path, bank)` generalizes the kit lister.
  `BankDrumKits` (bank 128) and the new `BankMelodicPresets` (bank 0) wrap
  it.
- `web/ui/gm.go`:
  - `programOptions(bankPath, cur)` builds the instrument select from the
    bank's bank-0 presets. It falls back to the GM table when there is no
    bank or the bank is unreadable.
  - The placeholder logic is now one helper, `withCurrent`, shared with
    `drumKitOptions`.

### N-018: drum key labels (`fc3480e`)

- `web/ui/gm.go`: `gmDrumNotes` holds the GM percussion map plus GS
  extensions (27-87), with short names.
- `web/ui/piano.go` renders it as `data-drum-names` JSON on `#piano-keys`.
- `app.js` `paintDrumLabels`:
  - It labels keys when the piano's channel is sfont with Drums on.
  - It runs at load and on octave changes, piano-channel changes, Drums
    changes, and pushed Drums changes (from `applyCtl`).
- `.piano-key` now stacks label and hint in a column. go-styl doesn't
  resolve a trailing `&`, so the label colours use explicit
  `.piano-key.white .drum-label` selectors.

### N-019: program change (`7c2163d`)

- `onMIDIMessage` handles `0xC0` and calls `programChange(prog)`.
- `programChange` picks the select on the piano's channel (kit, instrument
  or preset), sets it and dispatches `change`.
- It ignores programs the select doesn't offer.

## Design decisions

- **FX is toggled on a live synth, not by rebuilding it.** meltysynth checks
  the flag once per 64-frame block. The synth is always constructed with
  effects on, so the buffers exist and the flag is safe to flip both ways.
  When FX is turned back on, the old tail resumes, which is a faint ghost
  if toggled mid-phrase. That was accepted and noted on `SetFX`.
- **FXOff is inverted** so that old scenes, and the zero value, keep the
  bank's effects on.
- **FX also went on the song player.** The item named only sfont, but the
  MIDI player renders through the same synth and has the same doubling.
- **Only bank 0 is listed for instruments.** SFSynth never sends bank
  select, and meltysynth falls back to bank 0 for variations anyway.
- **Drum labels come from the GM/GS map, not the bank.** A probe of
  GeneralUser and FluidR3 kit presets showed why bank names don't work:
  - Instrument names are per group: "Crash Cymbal 1" also holds the ride
    samples.
  - Sample names are per recording: "Sine-750Hz", "Clap(L)".
  - FluidR3's kits are one "Misc. Percussion" instrument spanning keys.
  GS kits keep the roles, so one map serves them all. The SFX kit is the
  known exception.
- **Program change reuses each select's change handler** instead of posting
  directly. One path for clicks and buttons covers posting, echo marking
  and pushing to other tabs.

## Verification

- **Go tests:**
  - `TestBankFXToggle`: with FX off, the late tail energy after release is
    far lower.
  - `TestMidiPlayerFXToggle` and `TestSceneRoundTripBankFX`: a single
    `fxOff` lands in the scene and recalls per channel.
  - `TestProgramOptions`: the GM fallback, and bank names in program
    order.
  - `TestWithCurrent`, which tests the placeholder directly because the
    banks on hand fill every bank-0 program.
  - `TestDrumNotes`.
- **Headless Chrome (`ui_shot`):**
  - The FX toggle renders with its name, and clicking it sets `fxOff` in
    /api/state.
  - The SoundFont channel lists "0 · Grand Piano" … "127 · Gun Shot".
    The oscillator channel keeps the GM names.
  - Drum labels appear only in drums mode on the piano's channel. A
    screenshot at C2 reads Kick, Side Stick, Snare, ... Hi Bongo
    correctly.
- **Fake MIDIAccess** (new `--preload` use):
  - PC 40 set instrument 40, PC 25 set kit 25 in drums mode, and PC 5 set
    preset 5. Server state confirmed each.
  - Kit 3 and preset 40 were ignored, and notes still light keys.
- `go vet ./...` is clean and `go test ./...` is green.

## Notes

- N-009 (hardware MIDI check) now also asks for program buttons to be
  checked on a real keyboard.

## Next

Closed: N-015, N-020, N-018, N-019. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: N-009.
Full list: `ai_docs/todo/next-list.md`.
