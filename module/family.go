package module

import "slices"

// Family names one of the console's processing families: the colour-coded
// groups the strip's own sections belong to (see the --fam notes at the top
// of web/styles/main.styl). An insert's family sets the colour of its
// header tab, its name and its slider fills.
//
// A module names a family, never a colour. The palette belongs to the
// stylesheet, which maps each name to the colour the matching built-in
// section already uses, so a compressor plugin reads green like the strip's
// own Comp section, and no plugin can pull the console outside its palette
// (the Ui24R look depends on a closed set of colours).
type Family string

// The families a module can declare, each with the strip section that
// shares its colour. FamilyEffects is the default: an insert that declares
// nothing, or a name not listed here, inherits the Modules section's blue.
const (
	FamilyEffects  Family = "effects"  // blue: Reverb, Modules (the default)
	FamilyDynamics Family = "dynamics" // green: Gate, Comp
	FamilyEQ       Family = "eq"       // red: Filters, EQ
	FamilyInput    Family = "input"    // orange: the source row
	FamilyPan      Family = "pan"      // teal: the pan control
)

// Families lists every family the stylesheet maps, in declaration order.
// It returns a fresh slice so a caller (or a plugin) can't change the set
// that FamilyOf validates against.
func Families() []Family {
	return []Family{FamilyEffects, FamilyDynamics, FamilyEQ, FamilyInput, FamilyPan}
}

// FamilyMember is an optional interface: a module that also implements it
// declares its family, for example
//
//	func (c *Comp) Family() module.Family { return module.FamilyDynamics }
//
// It is deliberately not part of AudioModule. Adding a method there would
// break every plugin that doesn't define it, while an optional interface
// is found by a type assertion (FamilyOf), so modules that say nothing keep
// compiling and keep the Modules section's colour.
type FamilyMember interface {
	Family() Family
}

// FamilyOf reports the family m declares, or "" when it declares none or
// names one the stylesheet doesn't map. "" means "inherit the section's
// colour". An unknown name is dropped here rather than rendered: it would
// match no CSS rule and look the same anyway, and validating against
// Families() keeps third-party strings out of the page's markup. The
// plugin loader logs unknown names once at startup, so a plugin author
// still finds a typo.
//
// It calls into the module, so like Name and Params it runs on the
// control plane only (page render, plugin load), never the audio thread.
func FamilyOf(m AudioModule) Family {
	fm, ok := m.(FamilyMember)
	if !ok {
		return ""
	}
	if f := fm.Family(); slices.Contains(Families(), f) {
		return f
	}
	return ""
}
