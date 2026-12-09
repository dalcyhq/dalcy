package project

import "slices"

// Mask limits where a color change shows. Where its matte is 1 the changed picture shows, where it is 0 the picture as it
// was, and between them a mix.
type Mask struct {
	// Window is the shape the change is limited to; nil for the whole picture.
	Window *Window
	// Qualifier limits the change to the colors it names; nil for all colors.
	Qualifier *Qualifier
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

// Window is a power window: a rectangle, or the ellipse that fills it, in output pixels from the upper left.
type Window struct {
	Ellipse    bool
	X, Y, W, H int
	// Feather is how many pixels inside the edge the matte takes to rise from 0 to 1; 0 is a hard edge.
	Feather float64
}

// splitMask takes the `mask` field out of the fields of a color change and reads it. fields is not changed.
func (r *resolver) splitMask(tl *Timeline, p fieldPath, fields map[string]any) (*Mask, map[string]any, bool) {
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
	mask, ok := r.mask(tl, p.child("mask"), raw)
	return mask, rest, ok
}

func (r *resolver) mask(tl *Timeline, p fieldPath, v any) (*Mask, bool) {
	fields, _ := v.(map[string]any)
	if len(fields) == 0 || !r.onlyFields(p, fields, "qualifier", "window", "invert") {
		if len(fields) == 0 {
			r.d.errorf(CodeEffect, p, "mask takes qualifier, window and invert")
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
	if !hasQ && !hasW {
		r.d.errorf(CodeRequired, p, "mask needs a `qualifier` or a `window`")
		return nil, false
	}
	ok := true
	if hasQ {
		m.Qualifier, ok = r.qualifier(p.child("qualifier"), q)
	}
	if hasW {
		var good bool
		m.Window, good = r.window(tl, p.child("window"), w)
		ok = ok && good
	}
	return m, ok
}

func (r *resolver) qualifier(p fieldPath, v any) (*Qualifier, bool) {
	fields, _ := v.(map[string]any)
	if !r.onlyFields(p, fields, "hue", "sat", "luma", "soft") {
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

func (r *resolver) window(tl *Timeline, p fieldPath, v any) (*Window, bool) {
	fields, _ := v.(map[string]any)
	if !r.onlyFields(p, fields, "shape", "x", "y", "w", "h", "feather") {
		return nil, false
	}
	win := &Window{}
	shape, _ := fields["shape"].(string)
	if !slices.Contains([]string{"rect", "ellipse"}, shape) {
		r.d.errorf(CodeInvalid, p.child("shape"), "write shape: rect or ellipse")
		return nil, false
	}
	win.Ellipse = shape == "ellipse"
	for _, f := range []struct {
		name string
		to   *int
	}{{"x", &win.X}, {"y", &win.Y}, {"w", &win.W}, {"h", &win.H}} {
		n, ok := number(fields[f.name])
		if !ok || n != float64(int(n)) {
			r.d.errorf(CodeInvalid, p.child(f.name), "write a whole number of pixels")
			return nil, false
		}
		*f.to = int(n)
	}
	if win.X < 0 || win.Y < 0 || win.W <= 0 || win.H <= 0 || win.W > tl.Width-win.X || win.H > tl.Height-win.Y {
		r.d.errorf(CodeInvalid, p, "the window must be a part of the %dx%d picture", tl.Width, tl.Height)
		return nil, false
	}
	if f, set := fields["feather"]; set {
		n, ok := number(f)
		if !ok || n < 0 || n > float64(min(win.W, win.H))/2 {
			r.d.errorf(CodeInvalid, p.child("feather"), "write a number of pixels from 0 to half the window's smaller side")
			return nil, false
		}
		win.Feather = n
	}
	return win, true
}
