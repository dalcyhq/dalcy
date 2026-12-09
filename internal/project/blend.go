package project

import "strings"

// BlendMode is a way an upper video track mixes its colors with the picture below it.
type BlendMode struct {
	// Name is the value of a track's `blend`.
	Name string
	// Filter is the mode name that FFmpeg's `blend` filter takes.
	Filter string
	// OverFirst puts the upper track on FFmpeg's first input, its "top". The modes are not alike: FFmpeg's dodge,
	// burn, linearlight and vividlight take the blending picture first, and its overlay, softlight, hardlight, subtract
	// and divide take the base first. This sets the order for which each gives the editor's meaning of base and blend.
	OverFirst bool
}

// BlendModes lists the modes of a track's `blend`, with `normal` first. It is the one table that the resolver, the
// compiler, the check and `dalcy guide` read.
var BlendModes = []BlendMode{
	{"normal", "normal", true}, {"add", "addition", true}, {"multiply", "multiply", true}, {"screen", "screen", true},
	{"overlay", "overlay", false}, {"softlight", "softlight", false}, {"hardlight", "hardlight", false},
	{"difference", "difference", true}, {"exclusion", "exclusion", true}, {"darken", "darken", true},
	{"lighten", "lighten", true}, {"dodge", "dodge", true}, {"burn", "burn", true}, {"linearlight", "linearlight", true},
	{"vividlight", "vividlight", true}, {"subtract", "subtract", false}, {"divide", "divide", false},
}

// FindBlend returns the mode of a track's blend name, and whether the name is in the table.
func FindBlend(name string) (BlendMode, bool) {
	for _, m := range BlendModes {
		if m.Name == name {
			return m, true
		}
	}
	return BlendMode{}, false
}

// BlendNames lists the names in BlendModes.
func BlendNames() []string {
	names := make([]string, len(BlendModes))
	for i, m := range BlendModes {
		names[i] = m.Name
	}
	return names
}

// trackBlend reads `blend` of the track at index i. It returns the mode to place, or "" for normal stacking.
func (r *resolver) trackBlend(tp fieldPath, t Track, i int) string {
	if t.Blend == "" || t.Blend == "normal" {
		return ""
	}
	bp := tp.child("blend")
	switch {
	case t.Kind != KindVideo:
		r.d.errorf(CodeInvalid, bp, "blend is for video tracks; this track is `kind: %s`", t.Kind)
	case i == 0:
		r.d.errorf(CodeInvalid, bp, "blend mixes a track with the picture below it; the first track has none, so put the clip on an upper track")
	default:
		if _, ok := FindBlend(t.Blend); ok {
			return t.Blend
		}
		r.d.errorf(CodeUnsupported, bp, "blend %q is not supported; use %s", t.Blend, strings.Join(BlendNames(), ", "))
	}
	return ""
}
