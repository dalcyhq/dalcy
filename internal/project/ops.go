package project

import "image"

// Step is one op, with its range in frames of the program as the ops before it left it.
type Step struct {
	// From and To are the range; To is not included.
	From, To int
	// Layer is the picture change of a `layer.add`. It is nil for a `range.cut`, which removes the range.
	Layer *Layer
}

// Layer is a color change of part of the program's picture.
type Layer struct {
	ID string
	// Colors are applied in order.
	Colors []LayerColor
	// Rect is the part of the picture that changes; it is empty for the whole picture.
	Rect image.Rectangle
}

// LayerColor holds one constant `color` effect of a layer; 1 leaves a property as it is.
type LayerColor struct {
	Contrast, Gamma, Saturation float64
}

// Segment is a run of the composed base that the program shows: base frames [From, To) from program frame At on.
type Segment struct{ At, From, To int }

// Segments returns what the program shows of the base, in order. Without cuts it is the whole base.
func (tl *Timeline) Segments() []Segment {
	out := []Segment{{To: tl.BaseSoundFrames()}}
	for _, s := range tl.Steps {
		if s.Layer != nil {
			continue
		}
		var kept []Segment
		at := 0
		for _, seg := range out {
			end := seg.At + seg.To - seg.From
			// What is before the range, then what is after it.
			for _, part := range [][2]int{{seg.At, min(end, s.From)}, {max(seg.At, s.To), end}} {
				if length := part[1] - part[0]; length > 0 {
					from := seg.From + part[0] - seg.At
					kept = append(kept, Segment{At: at, From: from, To: from + length})
					at += length
				}
			}
		}
		out = kept
	}
	return out
}

// Frames returns the exclusive end frame of the program's picture.
func (tl *Timeline) Frames() int {
	base, n := tl.BaseFrames(), 0
	for _, s := range tl.Segments() {
		n += max(0, min(s.To, base)-s.From)
	}
	return n
}

// SoundFrames returns the exclusive end frame of the program's sound.
func (tl *Timeline) SoundFrames() int {
	n := 0
	for _, s := range tl.Segments() {
		n += s.To - s.From
	}
	return n
}

// FramesAfter returns the picture length of the program after the first n ops.
func (tl *Timeline) FramesAfter(n int) int {
	t := *tl
	t.Steps = tl.Steps[:n]
	return t.Frames()
}

// BaseFrame returns the frame of the composed base that program frame n shows.
func (tl *Timeline) BaseFrame(n int) int {
	for _, s := range tl.Segments() {
		if n < s.At+s.To-s.From {
			return s.From + n - s.At
		}
	}
	return n
}

// resolveOps reads the ops in order, each against the program the ones before it left. It stops at the first one that
// is wrong, since the later ones would be measured against a program that does not exist.
func (r *resolver) resolveOps(tl *Timeline) {
	ids := map[string]struct{}{}
	for _, c := range tl.Clips() {
		ids[c.ID] = struct{}{}
	}
	for i, o := range r.file.Ops {
		p := fieldPath{"ops"}.index(i)
		var step Step
		var ok bool
		switch o.Op {
		case "range.cut":
			step, ok = r.cut(tl, p, o)
		case "layer.add":
			step, ok = r.layer(tl, p, o, ids)
		default:
			r.d.errorf(CodeUnsupported, p.child("op"), "op %q is not supported; use range.cut or layer.add", o.Op)
		}
		if !ok {
			return
		}
		tl.Steps = append(tl.Steps, step)
	}
}

func (r *resolver) cut(tl *Timeline, p fieldPath, o Op) (Step, bool) {
	if o.ID != "" || o.Effects != nil || o.Rect != nil {
		r.d.errorf(CodeInvalid, p, "range.cut takes only `from` and `to`")
		return Step{}, false
	}
	from, fromOK := r.frame(tl, p.child("from"), o.From, true)
	to, toOK := r.frame(tl, p.child("to"), o.To, true)
	if !fromOK || !toOK {
		return Step{}, false
	}
	video, end := tl.Frames(), tl.SoundFrames()
	switch {
	case from < 0 || from >= to || to > end:
		r.d.errorf(CodeRange, p.child("to"), "frames %d-%d are not a range of the %d frames the program has at this step",
			from, to, end)
	case from == 0 && to >= video:
		r.d.errorf(CodeRange, p.child("to"), "cutting frames %d-%d would leave no picture", from, to)
	default:
		return Step{From: from, To: to}, true
	}
	return Step{}, false
}

func (r *resolver) layer(tl *Timeline, p fieldPath, o Op, ids map[string]struct{}) (Step, bool) {
	step := Step{To: tl.Frames(), Layer: &Layer{ID: o.ID}}
	if o.ID == "" {
		r.d.errorf(CodeRequired, p.child("id"), "layer.add needs an `id`")
		return step, false
	}
	if _, used := ids[o.ID]; used {
		r.d.errorf(CodeDuplicateID, p.child("id"), "id %q is already used", o.ID)
		return step, false
	}
	ids[o.ID] = struct{}{}

	// Without `from` or `to` the layer runs from the first frame, or to the last, that the program has now.
	video := step.To
	for _, end := range []struct {
		name, text string
		to         *int
	}{{"from", o.From, &step.From}, {"to", o.To, &step.To}} {
		if end.text != "" {
			n, ok := r.frame(tl, p.child(end.name), end.text, true)
			if !ok {
				return step, false
			}
			*end.to = n
		}
	}
	if step.From < 0 || step.From >= step.To || step.To > video {
		r.d.errorf(CodeRange, p.child("to"), "frames %d-%d are not a range of the %d frames of picture at this step",
			step.From, step.To, video)
		return step, false
	}
	if rc := o.Rect; rc != nil {
		if rc.X < 0 || rc.Y < 0 || rc.W <= 0 || rc.H <= 0 || rc.W > tl.Width-rc.X || rc.H > tl.Height-rc.Y {
			r.d.errorf(CodeInvalid, p.child("rect"), "rect must be a part of the %dx%d picture", tl.Width, tl.Height)
			return step, false
		}
		step.Layer.Rect = image.Rect(rc.X, rc.Y, rc.X+rc.W, rc.Y+rc.H)
	}
	return step, r.layerColors(p.child("effects"), o.Effects, step.Layer)
}

func (r *resolver) layerColors(p fieldPath, effects []map[string]any, layer *Layer) bool {
	if len(effects) == 0 {
		r.d.errorf(CodeRequired, p, "layer.add needs `effects`, such as [{color: {saturation: 0}}]")
		return false
	}
	for i, item := range effects {
		ip := p.index(i)
		fields, isMap := item["color"].(map[string]any)
		if len(item) != 1 || !isMap || len(fields) == 0 {
			r.d.errorf(CodeEffect, ip, "a layer effect is {color: {...}} with contrast, gamma or saturation")
			return false
		}
		if !r.onlyFields(ip.child("color"), fields, "contrast", "gamma", "saturation") {
			return false
		}
		c := LayerColor{Contrast: 1, Gamma: 1, Saturation: 1}
		for _, f := range []struct {
			name string
			kind valueKind
			to   *float64
		}{{"contrast", amount, &c.Contrast}, {"gamma", gamma, &c.Gamma}, {"saturation", amount, &c.Saturation}} {
			if v, set := fields[f.name]; set {
				n, ok := f.kind.read(v)
				if !ok || n < f.kind.min || n > f.kind.max {
					r.d.errorf(CodeInvalid, ip.child("color").child(f.name), "write %s", f.kind.want)
					return false
				}
				*f.to = n
			}
		}
		layer.Colors = append(layer.Colors, c)
	}
	return true
}
