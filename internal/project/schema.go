package project

import "slices"

// Op names. The resolver switches on them and `dalcy guide` lists them.
const (
	OpRangeCut  = "range.cut"
	OpLayerAdd  = "layer.add"
	OpClipLevel = "clip.level"
)

// OpNames lists the supported ops.
var OpNames = []string{OpRangeCut, OpLayerAdd, OpClipLevel}

// EffectNames lists the supported effects in the order the guide shows them.
var EffectNames = []string{
	"transform", "opacity", "color", "curves", "lut", "balance", "vignette", "blur", "sharpen", "mosaic", "chroma_key", "luma_key", "shape_mask", "stabilize",
	"video_denoise", "fade_in", "fade_out", "audio_eq", "hum", "denoise", "compress", "pan", "pitch",
}

// maskWindowFields are the fields of a window, which a garbage matte and a shape mask take too.
var maskWindowFields = []string{"shape", "x", "y", "w", "h", "feather", "follow"}

// windowInvertFields are the fields of a window and `invert`, which a garbage matte and a shape mask take.
var windowInvertFields = append(slices.Clone(maskWindowFields), "invert")

// fieldSets lists the fields each effect and each nested mapping accepts. The resolver rejects any other field, and
// `dalcy guide` prints these lists, so the guide and the check read one table. An effect that takes a bare value or a
// keyframe list has no entry.
var fieldSets = map[string][]string{
	"transform":      {"x", "y", "scale", "rotate", "follow"},
	"follow":         {"file", "offset"},
	"color":          {"exposure", "contrast", "saturation", "gamma", "temperature", "mask"},
	"curves":         append(slices.Clone(channels), "mask"),
	"lut":            {"file", "mask"},
	"balance":        append(slices.Clone(BalanceZones), "keep_lightness", "mask"),
	"balance.zone":   BalanceColors,
	"vignette":       {"strength", "mask"},
	"blur":           {"radius", "mask"},
	"sharpen":        {"amount", "size", "mask"},
	"mosaic":         {"size", "mask"},
	"chroma_key":     {"color", "similarity", "softness", "spill", "garbage"},
	"luma_key":       {"luma", "tolerance", "softness", "garbage"},
	"shape_mask":     append(slices.Clone(windowInvertFields), "matte"),
	"matte":          {"file", "source"},
	"layer.matte":    {"file", "speed", "from"},
	"stabilize":      {"smoothing", "zoom"},
	"video_denoise":  {"method", "strength"},
	"fade_in":        {"length"},
	"fade_out":       {"length"},
	"audio_eq":       {"bands"},
	"audio_eq.band":  {"type", "freq", "gain", "q"},
	"hum":            {"freq", "harmonics", "width"},
	"denoise":        {"method", "strength", "floor"},
	"pitch":          {"semitones", "keep"},
	"compress":       {"threshold", "ratio", "attack", "release", "makeup"},
	"keyframe":       {"at", "value", "ease"},
	"mask":           {"qualifier", "window", "matte", "invert"},
	"mask.qualifier": {"hue", "sat", "luma", "soft"},
	"mask.window":    maskWindowFields,
	"key.garbage":    windowInvertFields,
	"layer.color":    {"contrast", "gamma", "saturation"},
}

// windowKeyed lists the fields of a mask window that take a value or keyframes; the others are single values. The
// resolver reads these fields as curves and `dalcy guide` prints the list.
var windowKeyed = []string{"x", "y", "w", "h"}

// WindowKeyedFields returns the fields of `mask.window` that take keyframes.
func WindowKeyedFields() []string { return slices.Clone(windowKeyed) }

// EffectFields returns the fields effect name accepts, or nil when it takes a bare value or keyframe list.
func EffectFields(name string) []string { return slices.Clone(fieldSets[name]) }

// NestedFields returns the fields of a nested mapping: "keyframe", "mask", "mask.qualifier", "mask.window",
// "audio_eq.band", "balance.zone" or "layer.color".
func NestedFields(name string) []string { return slices.Clone(fieldSets[name]) }

// TransitionKinds lists the kinds a transition may have.
func TransitionKinds() []string { return slices.Clone(transitionKinds) }

// TransitionTable lists each kind with the xfade transition that renders it.
func TransitionTable() []TransitionKind { return slices.Clone(transitionTable) }

// TransitionBaseOnly reports whether kind is refused on a video track above the first.
func TransitionBaseOnly(kind string) bool {
	for _, k := range transitionTable {
		if k.Name == kind {
			return k.BaseOnly
		}
	}
	return false
}

// TransitionPaintsClear reports whether kind paints over a fully transparent base on a track above the first.
func TransitionPaintsClear(kind string) bool {
	for _, k := range transitionTable {
		if k.Name == kind {
			return k.PaintsClear
		}
	}
	return false
}

// TransitionCustom reports whether kind is a formula.
func TransitionCustom(kind string) bool {
	for _, k := range transitionTable {
		if k.Name == kind {
			return k.Custom
		}
	}
	return false
}

// TransitionXFade returns the xfade transition that renders kind, or "" for an unknown kind.
func TransitionXFade(kind string) string {
	for _, k := range transitionTable {
		if k.Name == kind {
			return k.XFade
		}
	}
	return ""
}

// Easings lists the ease names of a keyframe.
func Easings() []string { return slices.Clone(easings) }
