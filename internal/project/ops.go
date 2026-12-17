package project

import (
	"image"
	"slices"
	"strings"
)

// Step is one op. A time range uses the program frames at this step.
type Step struct {
	// From and To are the range; To is not included.
	From, To int
	Layer    *Layer
	// LevelClip is the clip changed before the program is composed.
	LevelClip *PlacedClip
}

// HasProgramOps reports whether the composed program needs a layer or cut.
func (tl *Timeline) HasProgramOps() bool {
	return slices.ContainsFunc(tl.Steps, func(s Step) bool { return s.LevelClip == nil })
}

// Layer is a color change of part of the program's picture.
type Layer struct {
	ID string
	// Effects are applied in order.
	Effects []LayerEffect
	// Rect is the part of the picture that changes; it is empty for the whole picture.
	Rect image.Rectangle
}

// LayerEffect is one picture change of a layer: exactly one of Color, Curves, LUT and Mosaic is set.
type LayerEffect struct {
	Color  *LayerColor
	Curves []Channel
	LUT    string
	Mosaic int
	// Mask limits where the change shows; nil for all of the layer.
	Mask *Mask
}

// Grade returns the effect as a clip's color change, for the effects that are not a constant color.
func (e LayerEffect) Grade() Grade { return Grade{Curves: e.Curves, LUT: e.LUT, Mosaic: e.Mosaic} }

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
		if s.Layer != nil || s.LevelClip != nil {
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
		case OpRangeCut:
			step, ok = r.cut(tl, p, o)
		case OpClipLevel:
			step, ok = r.level(tl, p, o)
		case OpLayerAdd:
			step, ok = r.layer(tl, p, o, ids)
		default:
			r.d.errorf(CodeUnsupported, p.child("op"), "op %q is not supported; use %s", o.Op, strings.Join(OpNames, " or "))
		}
		if !ok {
			return
		}
		tl.Steps = append(tl.Steps, step)
	}
}

func (r *resolver) cut(tl *Timeline, p fieldPath, o Op) (Step, bool) {
	if o.ID != "" || o.Rotate != nil || o.Effects != nil || o.Rect != nil {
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
	if o.Rotate != nil {
		r.d.errorf(CodeInvalid, p.child("rotate"), "layer.add takes no rotate")
		return Step{}, false
	}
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
	return step, r.layerEffects(tl, p.child("effects"), o.Effects, step.Layer, step.To-step.From)
}

func (r *resolver) layerEffects(tl *Timeline, p fieldPath, effects []map[string]any, layer *Layer, length int) bool {
	if len(effects) == 0 {
		r.d.errorf(CodeRequired, p, "layer.add needs `effects`, such as [{color: {saturation: 0}}]")
		return false
	}
	for i, item := range effects {
		ip := p.index(i)
		var name string
		var fields map[string]any
		for k, v := range item {
			name = k
			fields, _ = v.(map[string]any)
		}
		if len(item) != 1 || len(fields) == 0 || name != "color" && name != "curves" && name != "lut" && name != "mosaic" {
			r.d.errorf(CodeEffect, ip, "a layer effect is color, curves, lut or mosaic")
			return false
		}
		ep := ip.child(name)
		mask, rest, ok := r.splitMask(tl, ep, fields, length, nil)
		if !ok {
			return false
		}
		if mask != nil && !layer.Rect.Empty() {
			r.d.errorf(CodeInvalid, ep.child("mask"), "a layer with a `rect` takes no mask; give the window to the effect")
			return false
		}
		effect := LayerEffect{Mask: mask}
		switch name {
		case "color":
			effect.Color, ok = r.layerColor(ep, rest)
		case "curves":
			var g Grade
			g, ok = r.toneCurves(ep, rest)
			effect.Curves = g.Curves
		case "mosaic":
			var g Grade
			g, ok = r.mosaic(ep, rest)
			effect.Mosaic = g.Mosaic
		default:
			var g Grade
			g, ok = r.lut(ep, rest)
			effect.LUT = g.LUT
		}
		if !ok {
			return false
		}
		layer.Effects = append(layer.Effects, effect)
	}
	return true
}

func (r *resolver) layerColor(p fieldPath, fields map[string]any) (*LayerColor, bool) {
	if len(fields) == 0 || !r.onlyFields(p, fields, fieldSets["layer.color"]...) {
		if len(fields) == 0 {
			r.d.errorf(CodeEffect, p, "color takes contrast, gamma or saturation")
		}
		return nil, false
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
				r.d.errorf(CodeInvalid, p.child(f.name), "write %s", f.kind.want)
				return nil, false
			}
			*f.to = n
		}
	}
	return &c, true
}
