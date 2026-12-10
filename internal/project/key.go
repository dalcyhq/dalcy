package project

import (
	"slices"
	"strconv"
	"strings"
)

// ClipKey makes part of a clip's picture transparent. A chroma key clears the pixels near one color, a luma key those
// near one brightness.
type ClipKey struct {
	// Luma is true for a luma key, which has Level and Tolerance and uses Softness; a chroma key has the rest.
	Luma bool
	// Level is the luma, from 0 (black) to 1 (white) on the picture's full-range scale, that is cleared, and Tolerance how
	// far from it a pixel still is.
	Level, Tolerance float64
	// Matrix (`bt601` or `bt709`) and Range (`tv` or `pc`) are how the source picture is coded. The key works on
	// the picture converted to BT.601 full range, and its result is converted back.
	Matrix, Range string
	// Color is the key color, `#RRGGBB`.
	Color string
	// Similarity is how far from Color, as a fraction of the color range, a pixel is cleared. Softness is the width of the
	// ramp from cleared to kept past that distance.
	Similarity, Softness float64
	// Spill is how much of the key color's cast, on the pixels that are kept, is taken out: 0 for none, 1 for all that
	// despill removes.
	Spill float64
	// Garbage is the garbage matte: the window of the picture the key keeps, or with Invert the window it clears. Nil for
	// none. Its window is placed as the window of a mask is, in output pixels, with keys counted in the clip's frames.
	Garbage *Mask `json:",omitempty"`
}

// Defaults and limits of a chroma key.
const (
	DefaultSimilarity = 0.1
	DefaultSoftness   = 0.05
	MaxSimilarity     = 0.5
	MaxSoftness       = 0.5
)

// SpillColor returns the cast that despill takes out, `green` or `blue`, from the key color's strongest channel, or an
// empty string when the color is neither mainly green nor mainly blue.
func (k *ClipKey) SpillColor() string {
	r, g, b := k.rgb()
	switch {
	case g > r && g >= b:
		return "green"
	case b > r && b > g:
		return "blue"
	}
	return ""
}

func (k *ClipKey) rgb() (r, g, b uint64) {
	v, _ := strconv.ParseUint(k.Color[1:], 16, 32)
	return v >> 16 & 255, v >> 8 & 255, v & 255
}

// chromaKey reads `chroma_key: {color, similarity, softness, spill}` of a clip.
func (r *resolver) chromaKey(tl *Timeline, p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	if !r.onlyFields(p, fields, fieldSets["chroma_key"]...) {
		return false
	}
	if !r.keyable(p, "chroma_key", pc) {
		return false
	}
	k := &ClipKey{Similarity: DefaultSimilarity, Softness: DefaultSoftness}
	if !r.keyCoding(p, k, pc) {
		return false
	}
	k.Color, _ = fields["color"].(string)
	if !colorRe.MatchString(k.Color) {
		r.d.errorf(CodeRequired, p.child("color"), "chroma_key takes the color to clear as `color: \"#RRGGBB\"`")
		return false
	}
	ok := true
	for _, f := range []struct {
		name   string
		to     *float64
		lo, hi float64
	}{{"similarity", &k.Similarity, 0.01, MaxSimilarity}, {"softness", &k.Softness, 0, MaxSoftness}, {"spill", &k.Spill, 0, 1}} {
		ok = r.keyNumber(p.child(f.name), fields, f.name, f.to, f.lo, f.hi) && ok
	}
	if ok && k.Spill > 0 && k.SpillColor() == "" {
		r.d.errorf(CodeEffect, p.child("spill"), "spill removes a green or blue cast; the key color %s is neither", k.Color)
		ok = false
	}
	ok = r.garbage(tl, p, fields, k, pc) && ok
	pc.Key = k
	return ok
}

// keyMatrices and keyRanges are the codings a key renders on the pinned FFmpeg, by the names ffprobe gives them; each is
// tested. Any other value, including every BT.2020 variant and an unspecified one, is refused.
var (
	keyMatrices = map[string]string{"smpte170m": "bt601", "bt470bg": "bt601", "bt709": "bt709"}
	keyRanges   = []string{"tv", "pc"}
)

// keyCoding sets the matrix and range of the key from the source's probed coding, and refuses a source whose coding is not
// plain YUV in an accepted matrix and range: the key color means the color it names only when the picture is read with the
// matrix and range it was made with.
func (r *resolver) keyCoding(p fieldPath, k *ClipKey, pc *PlacedClip) bool {
	v := pc.Info.Video
	if !strings.HasPrefix(v.PixFmt, "yuv") {
		r.d.errorf(CodeEffect, p, "clip %s plays %s, coded as %s; a key works on YUV video", pc.Name(), pc.Media, v.PixFmt)
		return false
	}
	matrix, ok := keyMatrices[v.ColorSpace]
	if !ok || !slices.Contains(keyRanges, v.ColorRange) {
		r.d.errorf(CodeEffect, p, "clip %s plays %s, whose color matrix is %q and range %q; a key accepts the matrices smpte170m, bt470bg and bt709 "+
			"with the range tv or pc (tag the file, for example `-colorspace bt709 -color_range tv`)", pc.Name(), pc.Media, v.ColorSpace, v.ColorRange)
		return false
	}
	k.Matrix, k.Range = matrix, v.ColorRange
	return true
}

// lumaKey reads `luma_key: {luma, tolerance, softness}` of a clip. `luma` is required.
func (r *resolver) lumaKey(tl *Timeline, p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	if !r.onlyFields(p, fields, fieldSets["luma_key"]...) || !r.keyable(p, "luma_key", pc) {
		return false
	}
	k := &ClipKey{Luma: true, Tolerance: DefaultSimilarity, Softness: DefaultSoftness}
	if !r.keyCoding(p, k, pc) {
		return false
	}
	if _, set := fields["luma"]; !set {
		r.d.errorf(CodeRequired, p.child("luma"), "luma_key takes the luma to clear, from 0 (black) to 1 (white)")
		return false
	}
	ok := true
	for _, f := range []struct {
		name   string
		to     *float64
		lo, hi float64
	}{{"luma", &k.Level, 0, 1}, {"tolerance", &k.Tolerance, 0, 1}, {"softness", &k.Softness, 0, 1}} {
		ok = r.keyNumber(p.child(f.name), fields, f.name, f.to, f.lo, f.hi) && ok
	}
	ok = r.garbage(tl, p, fields, k, pc) && ok
	pc.Key = k
	return ok
}

// garbage reads `garbage: {shape, x, y, w, h, feather, invert}` of a key into k. The fields are those of a mask window,
// whose reader checks them, and `invert`: false keeps the window's inside and clears the rest, true clears the inside. A
// window has a size above 0 and lies inside the output picture, so none is empty.
func (r *resolver) garbage(tl *Timeline, p fieldPath, fields map[string]any, k *ClipKey, pc *PlacedClip) bool {
	raw, set := fields["garbage"]
	if !set {
		return true
	}
	gp := p.child("garbage")
	// The fields are checked here, before `invert` is taken out, so a wrong one is told every field garbage takes.
	if body, _ := raw.(map[string]any); !r.onlyFields(gp, body, fieldSets["key.garbage"]...) {
		return false
	}
	m, ok := r.invertWindow(tl, gp, raw, pc.Length(), "garbage")
	if !ok {
		return false
	}
	k.Garbage = m
	return true
}

// invertWindow reads `{shape, x, y, w, h, feather, invert}`, the fields of a mask window and `invert`, of the effect
// named name into a mask that has a window and nothing else. `invert: false` keeps the window's inside and clears the
// rest, true clears the inside. A window has a size above 0 and lies inside the output picture, so none is empty.
func (r *resolver) invertWindow(tl *Timeline, p fieldPath, raw any, length int, name string) (*Mask, bool) {
	body, _ := raw.(map[string]any)
	if len(body) == 0 {
		r.d.errorf(CodeEffect, p, "%s takes the fields of a window and invert", name)
		return nil, false
	}
	window := make(map[string]any, len(body))
	for field, v := range body {
		if field != "invert" {
			window[field] = v
		}
	}
	m := &Mask{}
	if v, set := body["invert"]; set {
		var good bool
		if m.Invert, good = v.(bool); !good {
			r.d.errorf(CodeInvalid, p.child("invert"), "write true or false")
			return nil, false
		}
	}
	var ok bool
	if m.Window, ok = r.window(tl, p, window, length); !ok {
		return nil, false
	}
	return m, true
}

// keyNumber reads the constant value of a key field into to when the field is present, and says why it is wrong when it
// is: a field written as null is wrong, not absent.
func (r *resolver) keyNumber(p fieldPath, fields map[string]any, name string, to *float64, lo, hi float64) bool {
	v, set := fields[name]
	if !set {
		return true
	}
	if _, list := v.([]any); list {
		r.d.errorf(CodeEffect, p, "a key's values are constant; write one number, not a list of keys")
		return false
	}
	n, good := number(v)
	if !good || n < lo || n > hi {
		r.d.errorf(CodeEffect, p, "write a number from %g to %g", lo, hi)
		return false
	}
	*to = n
	return true
}

// keyable reports whether a clip can take a key, and says why not when it cannot: it needs a video file's picture, with
// no transparency of its own, and at most one key.
func (r *resolver) keyable(p fieldPath, name string, pc *PlacedClip) bool {
	switch {
	case pc.Kind != ClipMedia || pc.Info == nil || pc.Info.Video == nil:
		r.d.errorf(CodeEffect, p, "%s needs a clip of a video file; an image, text or color clip has no picture to key", name)
	case pc.Info.Video.HasAlpha():
		r.d.errorf(CodeEffect, p, "clip %s plays %s, which has an alpha channel (%s); %s works on opaque video only",
			pc.Name(), pc.Media, pc.Info.Video.PixFmt, name)
	case pc.Key != nil:
		r.d.errorf(CodeEffect, p, "the clip already has a key; a clip takes one")
	default:
		return true
	}
	return false
}

// noKeyClash refuses the effects a key does not work with.
func (r *resolver) noKeyClash(p fieldPath, pc *PlacedClip) bool {
	switch {
	case pc.Key != nil && pc.ShapeMask != nil:
		r.d.errorf(CodeEffect, p, "clip %s has a key and a shape_mask; give the key a `garbage` matte instead", pc.Name())
	case pc.Key == nil:
		return true
	case pc.Stabilize != nil:
		r.d.errorf(CodeEffect, p, "clip %s has a key and stabilize; stabilize works on opaque video on the first track", pc.Name())
	case hasMaskedGrade(pc):
		r.d.errorf(CodeEffect, p, "clip %s has a key and a masked grade; a mask is not defined on keyed transparency", pc.Name())
	default:
		return true
	}
	return false
}

func hasMaskedGrade(pc *PlacedClip) bool {
	for _, g := range pc.Grades {
		if g.Mask != nil {
			return true
		}
	}
	return false
}

// noBaseKey refuses a key or a shape mask on the first video track: nothing is below it to show through.
func (r *resolver) noBaseKey(tp fieldPath, t Track, pt *PlacedTrack) {
	for j, raw := range t.Clips {
		for _, c := range pt.Clips {
			name := "key"
			if c.Key == nil {
				name = "shape_mask"
			}
			if (c.Key != nil || c.ShapeMask != nil) && c.ID == raw.ID && c.Path == tp.child("clips").index(j).String() {
				r.d.errorf(CodeEffect, tp.child("clips").index(j).child("effects"),
					"clip %s has a %s on the first video track; a %s shows the layers below, so put the clip on an upper track", c.Name(), name, name)
			}
		}
	}
}
