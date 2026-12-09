package project

import "slices"

// Mask limits where a color change shows. Where its matte is 1 the changed picture shows, where it is 0 the picture as it
// was, and between them a mix.
type Mask struct {
	// Window is the shape the change is limited to; nil for the whole picture.
	Window *Window
	// Invert swaps inside and outside.
	Invert bool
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
	if len(fields) == 0 || !r.onlyFields(p, fields, "window", "invert") {
		if len(fields) == 0 {
			r.d.errorf(CodeEffect, p, "mask takes window and invert")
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
	w, set := fields["window"]
	if !set {
		r.d.errorf(CodeRequired, p, "mask needs a `window`")
		return nil, false
	}
	m.Window, set = r.window(tl, p.child("window"), w)
	return m, set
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
