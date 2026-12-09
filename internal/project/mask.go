package project

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Mask limits where a color change shows. Where its matte is 1 the changed picture shows, where it is 0 the picture as it
// was, and between them a mix.
type Mask struct {
	// Window is the shape the change is limited to; nil for the whole picture.
	Window *Window
	// Qualifier limits the change to the colors it names; nil for all colors.
	Qualifier *Qualifier
	// Matte is a video file that gives the matte, in place of a window and a qualifier; nil for those.
	Matte *Matte `json:",omitempty"`
	// Invert swaps inside and outside.
	Invert bool
}

// Qualifier picks pixels by their color in the picture the change reads. An axis whose Set flag is false is not used.
// Hue is in degrees; a range whose first value is the larger runs through 0. Saturation is HSV's, luma is Rec. 709
// from the gamma-coded values, both from 0 to 1.
type Qualifier struct {
	Hue, Sat, Luma Range
	// Soft is how far outside a range a pixel is still partly picked, as a fraction of the axis (of 360 degrees for hue).
	Soft float64
}

// Range is the low and high end of one qualifier axis.
type Range struct {
	Lo, Hi float64
	Set    bool
}

// Window is a power window: a rectangle, or the ellipse that fills it, in output pixels from the upper left. Its box
// is a curve of the clip's frames, so the window can move and change size.
type Window struct {
	Ellipse    bool
	X, Y, W, H Curve
	// Feather is how many pixels inside the edge the matte takes to rise from 0 to 1; 0 is a hard edge.
	Feather float64
}

// MarshalJSON writes a window that does not move as it was written before windows had keys, with whole numbers for
// the box, so that the OTIO export of a project is the same; a keyed edge is written as its keys.
func (w Window) MarshalJSON() ([]byte, error) {
	edge := func(c Curve) any {
		if len(c) == 1 {
			return int(c[0].Value)
		}
		return c
	}
	return json.Marshal(struct {
		Ellipse    bool
		X, Y, W, H any
		Feather    float64
	}{w.Ellipse, edge(w.X), edge(w.Y), edge(w.W), edge(w.H), w.Feather})
}

// Keyed reports whether the window's box changes over the clip.
func (w *Window) Keyed() bool {
	return len(w.X) > 1 || len(w.Y) > 1 || len(w.W) > 1 || len(w.H) > 1
}

// Moves reports whether any edge of the window has keys that differ.
func (w *Window) Moves() bool {
	return slices.ContainsFunc([]Curve{w.X, w.Y, w.W, w.H}, func(c Curve) bool {
		return slices.ContainsFunc(c, func(k Key) bool { return k.Value != c[0].Value })
	})
}

// Box returns the window's box at a frame of the clip.
func (w *Window) Box(frame int) (x, y, bw, bh float64) {
	f := float64(frame)
	return w.X.At(f), w.Y.At(f), w.W.At(f), w.H.At(f)
}

// splitMask takes the `mask` field out of the fields of a color change and reads it. fields is not changed. length is
// the frames of the clip the mask is on, which keys of its window are counted in; 0 when there is no clip, and keys
// are refused. pc is the clip, nil when there is none, which a matte needs.
func (r *resolver) splitMask(tl *Timeline, p fieldPath, fields map[string]any, length int, pc *PlacedClip) (*Mask, map[string]any, bool) {
	raw, set := fields["mask"]
	if !set {
		return nil, fields, true
	}
	rest := make(map[string]any, len(fields))
	for k, v := range fields {
		if k != "mask" {
			rest[k] = v
		}
	}
	mask, ok := r.mask(tl, p.child("mask"), raw, length, pc)
	return mask, rest, ok
}

func (r *resolver) mask(tl *Timeline, p fieldPath, v any, length int, pc *PlacedClip) (*Mask, bool) {
	fields, _ := v.(map[string]any)
	if len(fields) == 0 || !r.onlyFields(p, fields, fieldSets["mask"]...) {
		if len(fields) == 0 {
			r.d.errorf(CodeEffect, p, "mask takes qualifier, window, matte and invert")
		}
		return nil, false
	}
	m := &Mask{}
	if inv, set := fields["invert"]; set {
		var ok bool
		if m.Invert, ok = inv.(bool); !ok {
			r.d.errorf(CodeInvalid, p.child("invert"), "write true or false")
			return nil, false
		}
	}
	q, hasQ := fields["qualifier"]
	w, hasW := fields["window"]
	if raw, hasM := fields["matte"]; hasM {
		if hasQ || hasW {
			r.d.errorf(CodeEffect, p.child("matte"), "a matte is the whole mask; leave the `qualifier` and the `window` out")
			return nil, false
		}
		var good bool
		m.Matte, good = r.matte(tl, p.child("matte"), raw, pc)
		return m, good
	}
	if !hasQ && !hasW {
		r.d.errorf(CodeRequired, p, "mask needs a `qualifier`, a `window` or a `matte`")
		return nil, false
	}
	ok := true
	if hasQ {
		m.Qualifier, ok = r.qualifier(p.child("qualifier"), q)
	}
	if hasW {
		var good bool
		m.Window, good = r.window(tl, p.child("window"), w, length)
		ok = ok && good
	}
	if m.Qualifier != nil && m.Window != nil && m.Window.Keyed() {
		// The matte expression has ten slots and the qualifier uses seven of them.
		r.d.errorf(CodeInvalid, p, "a mask with a keyed window takes no `qualifier`; use a fixed window or leave the qualifier out")
		return nil, false
	}
	return m, ok
}

func (r *resolver) qualifier(p fieldPath, v any) (*Qualifier, bool) {
	fields, _ := v.(map[string]any)
	if !r.onlyFields(p, fields, fieldSets["mask.qualifier"]...) {
		return nil, false
	}
	q := &Qualifier{}
	for _, a := range []struct {
		name string
		to   *Range
		max  float64
		wrap bool
		axis string
	}{{"hue", &q.Hue, 360, true, "degrees from 0 to 360"}, {"sat", &q.Sat, 1, false, "numbers from 0 to 1"},
		{"luma", &q.Luma, 1, false, "numbers from 0 to 1"}} {
		raw, set := fields[a.name]
		if !set {
			continue
		}
		pair, _ := raw.([]any)
		var lo, hi float64
		var loOK, hiOK bool
		if len(pair) == 2 {
			lo, loOK = number(pair[0])
			hi, hiOK = number(pair[1])
		}
		if !loOK || !hiOK || lo < 0 || hi < 0 || lo > a.max || hi > a.max || !a.wrap && lo > hi {
			r.d.errorf(CodeInvalid, p.child(a.name), "write [low, high] as %s, low first", a.axis)
			return nil, false
		}
		*a.to = Range{Lo: lo, Hi: hi, Set: true}
	}
	if !q.Hue.Set && !q.Sat.Set && !q.Luma.Set {
		r.d.errorf(CodeRequired, p, "a qualifier needs a `hue`, `sat` or `luma` range")
		return nil, false
	}
	if v, set := fields["soft"]; set {
		n, ok := number(v)
		if !ok || n < 0 || n > 0.5 {
			r.d.errorf(CodeInvalid, p.child("soft"), "write a fraction of the axis from 0 to 0.5")
			return nil, false
		}
		q.Soft = n
	}
	return q, true
}

// wholePixels is a window edge: a whole number of pixels, not negative.
var wholePixels = valueKind{read: func(v any) (float64, bool) {
	n, ok := number(v)
	return n, ok && n == float64(int(n))
}, min: 0, max: 1e5, want: "a whole number of pixels"}

func (r *resolver) window(tl *Timeline, p fieldPath, v any, length int) (*Window, bool) {
	fields, _ := v.(map[string]any)
	if !r.onlyFields(p, fields, fieldSets["mask.window"]...) {
		return nil, false
	}
	win := &Window{}
	shape, _ := fields["shape"].(string)
	if !slices.Contains([]string{"rect", "ellipse"}, shape) {
		r.d.errorf(CodeInvalid, p.child("shape"), "write shape: rect or ellipse")
		return nil, false
	}
	win.Ellipse = shape == "ellipse"
	edges := map[string]*Curve{"x": &win.X, "y": &win.Y, "w": &win.W, "h": &win.H}
	names := windowKeyed
	raw, followed := fields["follow"]
	if followed {
		names = []string{"w", "h"}
	}
	for _, name := range names {
		if _, keyed := fields[name].([]any); keyed && length == 0 {
			r.d.errorf(CodeKeyframe, p.child(name), "only a clip's window can be keyed; write a whole number of pixels")
			return nil, false
		}
		var ok bool
		if *edges[name], ok = r.curve(tl, p.child(name), fields[name], wholePixels, length); !ok {
			return nil, false
		}
	}
	if followed && !r.followWindow(tl, p, fields, raw, win, length) {
		return nil, false
	}
	if f, set := fields["feather"]; set {
		n, ok := number(f)
		if !ok || n < 0 {
			r.d.errorf(CodeInvalid, p.child("feather"), "write a number of pixels from 0 to half the window's smaller side")
			return nil, false
		}
		win.Feather = n
	}
	via := ""
	if followed {
		file, _ := raw.(map[string]any)["file"].(string)
		via = fmt.Sprintf(", where `follow` with %s puts it", file)
	}
	// Keys can differ between the four edges, so a keyed box is tested at every frame, not only at keys; a fixed one once.
	frames := 1
	if win.Keyed() {
		frames = length
	}
	for frame := range frames {
		x, y, bw, bh := win.Box(frame)
		switch {
		case bw <= 0 || bh <= 0 || x < 0 || y < 0 || x+bw > float64(tl.Width) || y+bh > float64(tl.Height):
			r.d.errorf(CodeInvalid, p, "the window must be a part of the %dx%d picture; at frame %d of the clip it is not%s", tl.Width, tl.Height, frame, via)
			return nil, false
		case win.Feather > min(bw, bh)/2:
			r.d.errorf(CodeInvalid, p.child("feather"), "write a number of pixels from 0 to half the window's smaller side; at frame %d the window is smaller", frame)
			return nil, false
		}
	}
	return win, true
}
