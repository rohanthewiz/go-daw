# Session: Plugin modules declare a family colour (N-031)

- **Session ID**: `e47fcf1f-ca91-44e3-ad92-9f58554f3b5a`
- **Date**: 2026-12-01 19:19
- **Branch**: `main`
- **Previous session doc**: `2026-1201-1907-n058-tutorial-demo-in-beats.md`

## What was asked

Next-list item **N-031**: "Let plugin modules declare their own `--fam`
family colour. Contingent on a plugin wanting one." Raised in
`2026-0811-2014-soundcraft-ui24r-console-restyle`, which noted that
`--fam` is set per section by `data-sect`, and that this is the hook if
plugins ever want their own colour.

## Premise check

The condition was re-checked before building, as for N-023:

- All five modules are effects inserts: builtin `delay` and `tremolo`,
  plugins `flanger`, `bass_xpander` and `cross_fader`. The Modules
  section's blue (`#3576b1`) is the right family colour for all of them.
- The crossfader panel's `--fam #3576b1` (N-026) is the palette's `blue`,
  so a `cross_fader` insert already matches its panel.
- So no plugin wanted a colour.

## Decision

The user was offered three options:

- decline and record the hook (recommended)
- build it now
- build it and have `bass_xpander` declare the EQ family

They chose **build it now**, with no module declaring a family yet.
Design choices:

- **A family name, not a colour.** Modules return a `module.Family`
  (`effects`, `dynamics`, `eq`, `input`, `pan`), and the stylesheet maps
  each name to the colour its section already uses. A compressor plugin
  then reads green like the strip's own Comp, and no plugin can take the
  Ui24R look outside its closed palette.
- **Optional interface, not a new `AudioModule` method.** It is
  `module.FamilyMember { Family() Family }`, found by a type assertion, so
  existing plugins compile unchanged and keep the Modules blue.
- **Unknown names are dropped, not rendered.** `FamilyOf` checks against
  `Families()`, so a typo renders blue (it would match no CSS rule anyway)
  and no third-party string reaches the markup. The loader logs it once at
  startup instead of on every render. The probe call there runs under the
  existing recover.
- **One source per family colour.** Each `.mod[data-fam="…"]` selector was
  added to its section's existing `--fam` rule. Pan's `.ctl-pan` rule also
  styles the readout, so pan gets its own `.mod[data-fam="pan"]` rule, and
  its `#12a0a0` became the palette entry `teal` (same value) so both rules
  share it.

## Changes

Code commit: `90db02d`.

- `module/family.go` (new): the `Family` type and constants, `Families()`
  (returns a fresh slice), `FamilyMember`, and `FamilyOf`.
- `module/loader.go`: warns once per plugin that declares an unknown
  family.
- `web/ui/channelstrip.go`: `renderModules` adds `data-fam` to the `.mod`
  element when `FamilyOf` returns a family. Rendering is server-only
  (app.js reloads after an add or remove), so no JS change was needed.
- `web/styles/main.styl`:
  - the header `--fam` note now covers module families
  - new palette entry `teal`
  - `.mod[data-fam]` selectors added to the family rules
  - `.ctl-pan` uses `teal`
- `README.md`: the plugin walkthrough has an "Optional: declare a family"
  step.
- Tests:
  - `module/family_test.go`: `TestFamilyOf` (known, none, empty, unknown,
    wrong case, nil) and `TestFamiliesIsACopy`.
  - `web/ui/channelstrip_test.go`: `TestModuleFamilyAttr` (`data-fam`
    only on the declaring insert's own `.mod`).
  - `web/family_test.go`: `TestModuleFamiliesStyled` compiles
    `main.styl` with go-styl and checks every `module.Families()` entry
    has a `.mod[data-fam]` rule whose `--fam` equals its reference
    section's.

The local `plugins/*.so` and `godaw` (both gitignored) were rebuilt,
because any change to the `module` package changes its hash and the old
`.so` files would no longer load.

## Verification

- `go vet ./...` clean, `go test ./...` green.
- Mutation checks, each restored afterwards:
  - dropping the pan module rule fails `TestModuleFamiliesStyled`
  - giving dynamics inserts `#47af47` instead of the section's
    `#47af46` fails `TestModuleFamiliesStyled`
  - skipping the `data-fam` append fails `TestModuleFamilyAttr`
  - letting any non-empty name through `FamilyOf` fails `TestFamilyOf`
- `go run ./arch_test_scripts/plugin_smoke`: all three plugins load, and
  all five modules process a block.
- Headless Chrome (`arch_test_scripts/ui_shot/shot.sh --js`, port 8137):
  - Six inserts were added to channel 1 through the API, and the
    server-rendered Modules section was swapped in. The server emitted
    no `data-fam`, as expected, since delay and flanger declare nothing.
  - Five inserts were then tagged with each family and one left plain.
  - Each insert's computed `--fam`, left border, name colour and slider
    fill matched its reference section: blue, green `#47af46`, red
    `#a83b3b`, orange `#c4673a` and teal `#12a0a0`; the plain insert
    stayed blue.
  - The screenshot matched.

## Notes

- No module declares a family, so the console looks the same as before.
  The first non-effects plugin (a compressor or an imager, say) only
  needs the one method.
- Adding a family later means adding a constant, a CSS rule and a
  `familySection` entry in `web/family_test.go`. The test fails with that
  instruction if the last is missing.

## Next

Closed: N-031. Declined: None. Raised: None. Deferred: None.
Promoted: None. Moved: None. Updated: None.
Full list: `ai_docs/todo/next-list.md`.
