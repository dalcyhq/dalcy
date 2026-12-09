package project

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Easing shapes the move into a key from the one before it.
const (
	EaseLinear = "linear"
	EaseIn     = "in"
	EaseOut    = "out"
	EaseInOut  = "in_out"
	EaseHold   = "hold"
)

var easings = []string{EaseLinear, EaseIn, EaseOut, EaseInOut, EaseHold}

// Key is one keyframe: a value at a number of frames from the clip's start.
type Key struct {
	Frame int
	Value float64
	Ease  string
}

// Curve is a value over a clip's life. It is empty when not set and has one key when constant. Keys are in frame
// order. Before the first key the value is the first key's, and after the last it is the last key's.
type Curve []Key

// At returns the value at the given number of frames from the clip's start. c must not be empty.
func (c Curve) At(frame float64) float64 {
	if frame <= float64(c[0].Frame) {
		return c[0].Value
	}
	for i := 1; i < len(c); i++ {
		a, b := c[i-1], c[i]
		if frame >= float64(b.Frame) {
			continue
		}
		u := (frame - float64(a.Frame)) / float64(b.Frame-a.Frame)
		switch b.Ease {
		case EaseIn:
			u *= u
		case EaseOut:
			u = 1 - (1-u)*(1-u)
		case EaseInOut:
			if u < 0.5 {
				u = 2 * u * u
			} else {
				u = 1 - 2*(1-u)*(1-u)
			}
		case EaseHold:
			u = 0
		}
		return a.Value + (b.Value-a.Value)*u
	}
	return c[len(c)-1].Value
}

// Effects are the picture changes and fades of a clip.
type Effects struct {
	// X and Y move the picture, in pixels, from its resting place. Scale multiplies its fitted size and Rotate turns it
	// clockwise in degrees, both about the centre.
	X, Y, Scale, Rotate Curve
	// Opacity runs from 0 (not seen) to 1.
	Opacity Curve
	// FadeIn and FadeOut are lengths in frames, of both picture and sound.
	FadeIn, FadeOut int
}

// Transformed reports whether the clip's picture is moved, resized or turned.
func (e *Effects) Transformed() bool {
	return len(e.X)+len(e.Y)+len(e.Scale)+len(e.Rotate) > 0
}

// number reads a plain YAML number.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

var volumeRe = regexp.MustCompile(`^([+-]?\d+(?:\.\d+)?)dB$`)

// decibels reads a level written as `-12dB`.
func decibels(v any) (float64, bool) {
	s, _ := v.(string)
	m := volumeRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(m[1], 64)
	return n, err == nil
}

// valueKind says how the values of one animatable parameter are written and what they may be.
type valueKind struct {
	read     func(any) (float64, bool)
	min, max float64
	want     string
}

var (
	pixels  = valueKind{read: number, min: -1e5, max: 1e5, want: "a number of pixels"}
	factor  = valueKind{read: number, min: 0.01, max: 20, want: "a factor from 0.01 to 20"}
	degrees = valueKind{read: number, min: -36000, max: 36000, want: "a number of degrees"}
	opacity = valueKind{read: number, min: 0, max: 1, want: "a number from 0 to 1"}
	level   = valueKind{read: decibels, min: -200, max: 40, want: "decibels up to 40dB, such as -12dB"}
)

// curve reads a value or a list of `{at, value, ease}` keys for a clip of the given length.
func (r *resolver) curve(tl *Timeline, p fieldPath, v any, kind valueKind, length int) (Curve, bool) {
	value := func(p fieldPath, v any) (float64, bool) {
		n, ok := kind.read(v)
		if !ok || n < kind.min || n > kind.max {
			r.d.errorf(CodeInvalid, p, "invalid value %v; write %s", v, kind.want)
			return 0, false
		}
		return n, true
	}
	list, keyed := v.([]any)
	if !keyed {
		n, ok := value(p, v)
		return Curve{{Value: n}}, ok
	}
	if len(list) == 0 {
		r.d.errorf(CodeKeyframe, p, "a list of keys needs at least one")
		return nil, false
	}
	var out Curve
	ok := true
	for i, item := range list {
		kp := p.index(i)
		m, isMap := item.(map[string]any)
		if !isMap || !r.onlyFields(kp, m, "at", "value", "ease") {
			if !isMap {
				r.d.errorf(CodeKeyframe, kp, "a key is written {at: 1s, value: ..., ease: ...}")
			}
			ok = false
			continue
		}
		at, _ := m["at"].(string)
		frame, atOK := r.frame(tl, kp.child("at"), at, true)
		n, valueOK := value(kp.child("value"), m["value"])
		ease := EaseLinear
		if e, set := m["ease"]; set {
			ease, _ = e.(string)
		}
		switch {
		case !atOK || !valueOK:
			ok = false
		case !slices.Contains(easings, ease):
			r.d.errorf(CodeKeyframe, kp.child("ease"), "unknown ease %q; use %s", ease, strings.Join(easings, ", "))
			ok = false
		case frame < 0 || frame > length:
			r.d.errorf(CodeKeyframe, kp.child("at"), "the key at frame %d is outside the clip of %d frames", frame, length)
			ok = false
		case len(out) > 0 && frame <= out[len(out)-1].Frame:
			r.d.errorf(CodeKeyframe, kp.child("at"), "keys are written in time order, each later than the one before")
			ok = false
		default:
			out = append(out, Key{Frame: frame, Value: n, Ease: ease})
		}
	}
	return out, ok
}

// onlyFields reports every field of m that is not one of the names.
func (r *resolver) onlyFields(p fieldPath, m map[string]any, names ...string) bool {
	ok := true
	for k := range m {
		if !slices.Contains(names, k) {
			r.d.errorf(CodeUnknownField, p.child(k), "unknown field %q; use %s", k, strings.Join(names, ", "))
			ok = false
		}
	}
	return ok
}

// effects reads the `effects` list of a clip of the given length on a track of the given kind.
func (r *resolver) effects(tl *Timeline, trackKind string, p fieldPath, c Clip, pc *PlacedClip) bool {
	ok := true
	seen := map[string]struct{}{}
	for i, item := range c.Effects {
		ip := p.child("effects").index(i)
		if len(item) != 1 {
			r.d.errorf(CodeEffect, ip, "each item of `effects` names one effect")
			ok = false
			continue
		}
		for name, body := range item {
			ep := ip.child(name)
			if _, twice := seen[name]; twice {
				r.d.errorf(CodeEffect, ep, "the clip already has %s", name)
				ok = false
				continue
			}
			seen[name] = struct{}{}
			if trackKind == KindAudio && (name == "transform" || name == "opacity") {
				r.d.errorf(CodeEffect, ep, "%s changes the picture; an audio track has none", name)
				ok = false
				continue
			}
			ok = r.effect(tl, ep, name, body, pc) && ok
		}
	}
	return ok
}

func (r *resolver) effect(tl *Timeline, p fieldPath, name string, body any, pc *PlacedClip) bool {
	fields, _ := body.(map[string]any)
	ok := true
	switch name {
	case "transform":
		if len(fields) == 0 || !r.onlyFields(p, fields, "x", "y", "scale", "rotate") {
			if len(fields) == 0 {
				r.d.errorf(CodeEffect, p, "transform takes x, y, scale or rotate")
			}
			return false
		}
		for _, f := range []struct {
			name string
			kind valueKind
			to   *Curve
		}{{"x", pixels, &pc.X}, {"y", pixels, &pc.Y}, {"scale", factor, &pc.Scale}, {"rotate", degrees, &pc.Rotate}} {
			if v, set := fields[f.name]; set {
				var good bool
				*f.to, good = r.curve(tl, p.child(f.name), v, f.kind, pc.Length())
				ok = ok && good
			}
		}
	case "opacity":
		pc.Opacity, ok = r.curve(tl, p, body, opacity, pc.Length())
	case "fade_in", "fade_out":
		if !r.onlyFields(p, fields, "length") {
			return false
		}
		text, _ := fields["length"].(string)
		length, good := r.frame(tl, p.child("length"), text, true)
		if !good {
			return false
		}
		if length < 1 || length > pc.Length() {
			r.d.errorf(CodeEffect, p.child("length"), "a fade lasts from 1 frame to the clip's %d", pc.Length())
			return false
		}
		if name == "fade_in" {
			pc.FadeIn = length
		} else {
			pc.FadeOut = length
		}
	default:
		r.d.errorf(CodeEffect, p, "unknown effect %q; use transform, opacity, fade_in or fade_out", name)
		return false
	}
	return ok
}
