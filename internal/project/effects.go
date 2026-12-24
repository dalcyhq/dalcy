package project

import (
	"bufio"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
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

// Grade is one change of a clip's source picture. Exactly one of Color, Curves, LUT, Balance, Vignette, Blur, Sharpen
// and Mosaic is set.
type Grade struct {
	Color  *Color
	Curves []Channel
	// Balance moves the colors of the shadows, mids and highlights.
	Balance *Balance
	// Vignette is the strength of a corner darkening, from MinVignette to 1; 0 for none.
	Vignette float64
	// Blur is the Gaussian sigma, in pixels of the output picture, over the clip's life.
	Blur Curve
	// Sharpen is an unsharp mask on the luma.
	Sharpen *Sharpen
	// Mosaic pixelates square blocks of this many pixels on each side.
	Mosaic int `json:"Mosaic,omitempty"`
	// LUT is a 3D lookup table file, relative to Timeline.Dir unless absolute.
	LUT string
	// Mask limits where the change shows; nil for the whole picture.
	Mask *Mask
}

// Color holds the values of a `color` effect; an empty curve leaves that property as it is. Exposure is in stops,
// Temperature in kelvin; Contrast, Saturation and Gamma are 1 when unchanged.
type Color struct {
	Exposure, Contrast, Saturation, Gamma, Temperature Curve
}

// BalanceZones and BalanceColors name the rows and columns of Balance.Offsets, the order `colorbalance` takes them in.
var (
	BalanceZones  = []string{"shadows", "mids", "highlights"}
	BalanceColors = []string{"red", "green", "blue"}
)

// MinVignette is the weakest vignette strength; anything under it cannot be seen.
const MinVignette = 0.05

// Balance holds the offsets of a `balance` effect, by zone and then by color, from -1 to 1 and 0 when unchanged.
type Balance struct {
	Offsets       [3][3]float64
	KeepLightness bool
}

// Channel is the tone curve of one channel (`master`, `red`, `green` or `blue`) through points from 0 to 1.
type Channel struct {
	Name   string
	Points [][2]float64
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
	// Grades are applied to the source picture in this order.
	Grades []Grade
	// EQ is applied to the clip's source sound in this order, then Denoise (0 for none, else MinDenoise to 1), before the fades and
	// the volume.
	EQ []Band
	// Hum is applied after EQ and before Denoise, or is nil.
	Hum *Hum
	// Pan places the clip's sound between the left (-1) and right (1) speaker; empty leaves it as it is.
	Pan Curve
	// Pitch shifts the clip's sound, or is nil.
	Pitch *Pitch
	// Denoise is the strength, and DenoiseFloor the noise level in dB that it is set for. DenoiseMethod is
	// DenoiseFFT ("afftdn", which uses the floor) or DenoiseNLM ("anlmdn", which has none).
	Denoise, DenoiseFloor float64
	DenoiseMethod         string
	// Compress evens out the clip's source sound after Denoise, or is nil.
	Compress *Compress
	// Stabilize removes camera shake from the clip's source picture, or is nil.
	Stabilize *Stabilize
	// Key clears part of the clip's source picture before the grades, or is nil.
	Key *ClipKey
	// ShapeMask clears the clip's picture outside its window (inside, with Invert) after the grades, or is nil.
	ShapeMask *Mask `json:",omitempty"`
	// VideoDenoise removes grain from the clip's source picture before the key and the grades, or is nil.
	VideoDenoise *VideoDenoise
}

// VideoDenoise holds the values of a `video_denoise` effect: Method is one of VideoDenoiseMethods, Strength runs from
// MinVideoDenoise to 1.
type VideoDenoise struct {
	Method   string
	Strength float64
}

// MinVideoDenoise is the weakest strength of a `video_denoise` effect.
const MinVideoDenoise = 0.1

// VideoDenoiseMethods are the methods of a `video_denoise` effect; the first is the default.
var VideoDenoiseMethods = []string{"hqdn3d", "nlmeans"}

// Stabilize holds the values of a `stabilize` effect. Smoothing is the number of frames on each side of a frame
// that the camera path is averaged over. AutoZoom asks for the least zoom that keeps the moving picture inside the
// frame; otherwise Zoom is the fixed zoom in percent.
type Stabilize struct {
	Smoothing int
	Zoom      float64
	AutoZoom  bool
}

// MaxStabilizeZoom is the largest zoom in percent of a `stabilize` effect.
const MaxStabilizeZoom = 50

// MaxStabilizeFrames is the most frames of smoothing that vidstabtransform accepts.
const MaxStabilizeFrames = 1000

// MaxStabilizeSmoothing is the longest smoothing, in seconds, of a `stabilize` effect.
const MaxStabilizeSmoothing = 5

// PanLeft and PanRight are the ends of a `pan` effect; 0 is the centre and changes nothing.
const (
	PanLeft  = -1
	PanRight = 1
)

// PanGains returns the left and right gain of a pan position. The louder side keeps its level, so 0 changes nothing
// and a mono sound, which has the same level on both sides, goes wholly to one side at -1 or 1.
func PanGains(p float64) (left, right float64) {
	return min(1, 1-p), min(1, 1+p)
}

// Band is one filter of an `audio_eq` effect: a `highpass` or `lowpass` at Freq Hz, or a `peak` at Freq Hz that
// changes the level by Gain dB over a width given by Q.
type Band struct {
	Type          string
	Freq, Gain, Q float64
}

// Hum holds the values of a `hum` effect: notches at Freq Hz and its first Harmonics multiples (the base counts as
// one), each Width in Q.
type Hum struct {
	Freq, Harmonics int
	Width           float64
}

// The denoise methods. DenoiseFFT is the default, so a project that names none keeps its filter text.
const (
	DenoiseFFT = "fft"
	DenoiseNLM = "nlm"
)

// DenoiseMethods lists the denoise methods, and HumFreqs the mains frequencies of `hum`, for `dalcy guide`.
var (
	DenoiseMethods = []string{DenoiseFFT, DenoiseNLM}
	HumFreqs       = []float64{50, 60}
)

// MaxHumHarmonics is the most notches a `hum` effect adds. Its highest, 480 Hz, is far under half the lowest sample
// rate (8 kHz), so no notch can reach the rate's limit.
const MaxHumHarmonics = 8

// Compress holds the values of a `compress` effect or track field. Threshold is in dB (-60 to 0), Ratio is 1.1 to 20,
// Attack and Release are in milliseconds and Makeup is in dB.
type Compress struct {
	Threshold, Ratio, Attack, Release, Makeup float64
}

// MinDenoise is the smallest denoise strength: 40 dB of reduction times it is afftdn's least, 0.4 dB.
const MinDenoise = 0.01

// maxBands is the most bands one audio_eq has.
const maxBands = 8

// Transformed reports whether the clip's picture is moved, resized or turned.
func (e *Effects) Transformed() bool {
	return len(e.X)+len(e.Y)+len(e.Scale)+len(e.Rotate) > 0
}

// None reports whether the clip has no effect at all. It walks the fields of Effects, so an effect added later counts
// without a second list to keep. reflect is the only way to do that: no static construct lists a struct's fields.
func (e *Effects) None() bool {
	v := reflect.ValueOf(*e)
	for i := range v.NumField() {
		f := v.Field(i)
		switch f.Kind() {
		case reflect.Slice, reflect.Map:
			if f.Len() > 0 {
				return false
			}
		default:
			if !f.IsZero() {
				return false
			}
		}
	}
	return true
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
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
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
	panning = valueKind{read: number, min: PanLeft, max: PanRight, want: "a number from -1 (left) to 1 (right)"}
	level   = valueKind{read: decibels, min: -200, max: 40, want: "decibels up to 40dB, such as -12dB"}

	stops  = valueKind{read: number, min: -3, max: 3, want: "a number of stops from -3 to 3"}
	amount = valueKind{read: number, min: 0, max: 3, want: "a number from 0 to 3, where 1 changes nothing"}
	gamma  = valueKind{read: number, min: 0.1, max: 10, want: "a number from 0.1 to 10, where 1 changes nothing"}
	kelvin = valueKind{read: number, min: 1000, max: 40000, want: "a temperature in kelvin from 1000 to 40000"}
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
		if !isMap || !r.onlyFields(kp, m, fieldSets["keyframe"]...) {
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

// onlyFields reports every field of m that is not one of the names, in name order so the report is the same each run.
func (r *resolver) onlyFields(p fieldPath, m map[string]any, names ...string) bool {
	ok := true
	for _, k := range slices.Sorted(maps.Keys(m)) {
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
			if trackKind == KindAudio && name != "fade_in" && name != "fade_out" && name != "audio_eq" && name != "hum" && name != "denoise" && name != "compress" && name != "pan" && name != "pitch" {
				r.d.errorf(CodeEffect, ep, "%s changes the picture; an audio track has none", name)
				ok = false
				continue
			}
			ok = r.effect(tl, ep, name, body, pc) && ok
		}
	}
	if pc.Stabilize != nil && slices.ContainsFunc(pc.Grades, func(g Grade) bool { return g.Mask != nil }) {
		// A mask window is placed on the picture as the clip is fitted; stabilizing moves that picture under it.
		r.d.errorf(CodeEffect, p.child("effects"), "clip %s has stabilize and a masked grade; the window would not move with the picture", pc.Name())
		ok = false
	}
	return r.noKeyClash(p.child("effects"), pc) && ok
}

func (r *resolver) effect(tl *Timeline, p fieldPath, name string, body any, pc *PlacedClip) bool {
	fields, _ := body.(map[string]any)
	ok := true
	switch name {
	case "transform":
		if len(fields) == 0 || !r.onlyFields(p, fields, fieldSets["transform"]...) {
			if len(fields) == 0 {
				r.d.errorf(CodeEffect, p, "transform takes x, y, scale or rotate")
			}
			return false
		}
		if raw, set := fields["follow"]; set {
			return r.followTransform(tl, p, fields, raw, pc)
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
	case "color", "curves", "lut", "balance", "vignette", "blur", "sharpen", "mosaic":
		mask, rest, good := r.splitMask(tl, p, fields, pc.Length(), pc)
		if !good {
			return false
		}
		if mask != nil && (pc.Kind == ClipImage || pc.Kind == ClipText) {
			r.d.errorf(CodeEffect, p.child("mask"), "a mask works on video and color clips; an image or text clip has transparency")
			return false
		}
		var grade Grade
		switch name {
		case "color":
			grade, good = r.color(tl, p, rest, pc.Length())
		case "curves":
			grade, good = r.toneCurves(p, rest)
		case "balance":
			grade, good = r.balance(p, rest)
		case "vignette":
			grade, good = r.vignette(p, rest)
		case "blur":
			grade, good = r.blur(tl, p, rest, pc.Length())
		case "sharpen":
			grade, good = r.sharpen(p, rest)
		case "mosaic":
			grade, good = r.mosaic(p, rest)
		default:
			grade, good = r.lut(p, rest)
		}
		if good {
			grade.Mask = mask
			pc.Grades = append(pc.Grades, grade)
		}
		return good
	case "fade_in", "fade_out":
		if !r.onlyFields(p, fields, fieldSets[name]...) {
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
	case "audio_eq":
		return r.audioEQ(tl, p, fields, pc)
	case "hum":
		return r.hum(p, fields, pc)
	case "pan":
		if !pc.Audio {
			r.d.errorf(CodeEffect, p, "the clip plays no sound to pan")
			return false
		}
		pc.Pan, ok = r.curve(tl, p, body, panning, pc.Length())
	case "pitch":
		return r.pitch(tl, p, fields, pc)
	case "denoise":
		return r.denoise(p, fields, pc)
	case "compress":
		return r.clipCompress(p, fields, pc)
	case "stabilize":
		return r.stabilize(tl, p, fields, pc)
	case "video_denoise":
		return r.videoDenoise(p, fields, pc)
	case "chroma_key":
		return r.chromaKey(tl, p, fields, pc)
	case "luma_key":
		return r.lumaKey(tl, p, fields, pc)
	case "shape_mask":
		return r.shapeMask(tl, p, fields, pc)
	default:
		r.d.errorf(CodeEffect, p, "unknown effect %q; use %s", name, strings.Join(EffectNames, ", "))
		return false
	}
	return ok
}

// stabilize reads the `stabilize` effect: `smoothing` (a time, 0.5s by default) and `zoom` (`auto`, the default, or
// a percent).
func (r *resolver) stabilize(tl *Timeline, p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	if !r.onlyFields(p, fields, fieldSets["stabilize"]...) {
		return false
	}
	if pc.Kind != ClipMedia || pc.Info == nil || pc.Info.Video == nil {
		r.d.errorf(CodeEffect, p, "stabilize needs a clip of a video file")
		return false
	}
	if pc.Info.Video.HasAlpha() {
		r.d.errorf(CodeEffect, p, "clip %s plays %s, which has an alpha channel (%s); stabilize works on opaque video only", pc.Name(), pc.Media, pc.Info.Video.PixFmt)
		return false
	}
	if pc.Retime != nil {
		r.d.errorf(CodeEffect, p, "clip %s has a speed; stabilize does not work on a retimed clip", pc.Name())
		return false
	}
	s := &Stabilize{Smoothing: max(1, tl.FPS/2), AutoZoom: true}
	if v, set := fields["smoothing"]; set {
		text, _ := v.(string)
		n, good := r.frame(tl, p.child("smoothing"), text, true)
		if !good {
			return false
		}
		if most := min(MaxStabilizeSmoothing*tl.FPS, MaxStabilizeFrames); n < 1 || n > most {
			r.d.errorf(CodeEffect, p.child("smoothing"), "smoothing lasts from 1 frame to %d frames (at most %ds)", most, MaxStabilizeSmoothing)
			return false
		}
		s.Smoothing = n
	}
	if v, set := fields["zoom"]; set && v != "auto" {
		z, good := number(v)
		if !good || math.IsNaN(z) || z < 0 || z > MaxStabilizeZoom {
			r.d.errorf(CodeEffect, p.child("zoom"), "write `auto` or a zoom in percent from 0 to %d", MaxStabilizeZoom)
			return false
		}
		s.Zoom, s.AutoZoom = z, false
	}
	pc.Stabilize = s
	return true
}

// videoDenoise reads the `video_denoise` effect: `method` (hqdn3d by default) and `strength` (0.5 by default).
func (r *resolver) videoDenoise(p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	if !r.onlyFields(p, fields, fieldSets["video_denoise"]...) {
		return false
	}
	switch {
	case pc.Kind != ClipMedia || pc.Info == nil || pc.Info.Video == nil:
		r.d.errorf(CodeEffect, p, "video_denoise needs a clip of a video file")
	case pc.Info.Video.HasAlpha():
		r.d.errorf(CodeEffect, p, "clip %s plays %s, which has an alpha channel (%s); video_denoise works on opaque video only",
			pc.Name(), pc.Media, pc.Info.Video.PixFmt)
	case pc.Retime != nil:
		r.d.errorf(CodeEffect, p, "clip %s has a speed; video_denoise does not work on a retimed clip", pc.Name())
	case pc.VideoDenoise != nil:
		r.d.errorf(CodeEffect, p, "the clip already has video_denoise; a clip takes one")
	default:
		d := &VideoDenoise{Method: VideoDenoiseMethods[0], Strength: 0.5}
		if v, set := fields["method"]; set {
			m, _ := v.(string)
			if !slices.Contains(VideoDenoiseMethods, m) {
				r.d.errorf(CodeEffect, p.child("method"), "write one of %s", strings.Join(VideoDenoiseMethods, ", "))
				return false
			}
			d.Method = m
		}
		if v, set := fields["strength"]; set {
			s, good := number(v)
			if !good || math.IsNaN(s) || s < MinVideoDenoise || s > 1 {
				r.d.errorf(CodeEffect, p.child("strength"), "write a strength from %g to 1", MinVideoDenoise)
				return false
			}
			d.Strength = s
		}
		pc.VideoDenoise = d
		return true
	}
	return false
}

func (r *resolver) color(tl *Timeline, p fieldPath, fields map[string]any, length int) (Grade, bool) {
	if len(fields) == 0 || !r.onlyFields(p, fields, fieldSets["color"]...) {
		if len(fields) == 0 {
			r.d.errorf(CodeEffect, p, "color takes exposure, contrast, saturation, gamma or temperature")
		}
		return Grade{}, false
	}
	var c Color
	ok := true
	for _, f := range []struct {
		name string
		kind valueKind
		to   *Curve
	}{{"exposure", stops, &c.Exposure}, {"contrast", amount, &c.Contrast}, {"saturation", amount, &c.Saturation},
		{"gamma", gamma, &c.Gamma}, {"temperature", kelvin, &c.Temperature}} {
		if v, set := fields[f.name]; set {
			var good bool
			*f.to, good = r.curve(tl, p.child(f.name), v, f.kind, length)
			ok = ok && good
		}
	}
	return Grade{Color: &c}, ok
}

// balance reads the `balance` effect: a map of red, green and blue offsets for each of shadows, mids and highlights.
func (r *resolver) balance(p fieldPath, fields map[string]any) (Grade, bool) {
	if !r.onlyFields(p, fields, fieldSets["balance"]...) {
		return Grade{}, false
	}
	var b Balance
	ok, moved := true, false
	for i, zone := range BalanceZones {
		v, set := fields[zone]
		if !set {
			continue
		}
		zp := p.child(zone)
		offsets, _ := v.(map[string]any)
		if len(offsets) == 0 || !r.onlyFields(zp, offsets, fieldSets["balance.zone"]...) {
			if len(offsets) == 0 {
				r.d.errorf(CodeEffect, zp, "write offsets for %s", strings.Join(BalanceColors, ", "))
			}
			ok = false
			continue
		}
		for j, color := range BalanceColors {
			if o, set := offsets[color]; set {
				n, good := number(o)
				if !good || n < -1 || n > 1 {
					r.d.errorf(CodeEffect, zp.child(color), "write an offset from -1 to 1")
					ok = false
					continue
				}
				b.Offsets[i][j] = n
				moved = moved || n != 0
			}
		}
	}
	if v, set := fields["keep_lightness"]; set {
		var good bool
		if b.KeepLightness, good = v.(bool); !good {
			r.d.errorf(CodeEffect, p.child("keep_lightness"), "write true or false")
			ok = false
		}
	}
	if ok && !moved {
		r.d.errorf(CodeEffect, p, "balance changes nothing; give a shadows, mids or highlights offset other than 0")
		return Grade{}, false
	}
	return Grade{Balance: &b}, ok
}

// vignette reads the `vignette` effect: `strength` from MinVignette to 1.
func (r *resolver) vignette(p fieldPath, fields map[string]any) (Grade, bool) {
	if !r.onlyFields(p, fields, fieldSets["vignette"]...) {
		return Grade{}, false
	}
	s, good := number(fields["strength"])
	if !good || s < MinVignette || s > 1 {
		r.d.errorf(CodeEffect, p.child("strength"), "write a strength from %g to 1", MinVignette)
		return Grade{}, false
	}
	return Grade{Vignette: s}, true
}

var channels = []string{"master", "red", "green", "blue"}

// curveSteps scales an input of a curve, which is applied to 8-bit color, to its index. FFmpeg refuses two points
// with one index.
const curveSteps = 255

func (r *resolver) toneCurves(p fieldPath, fields map[string]any) (Grade, bool) {
	if len(fields) == 0 || !r.onlyFields(p, fields, fieldSets["curves"]...) {
		if len(fields) == 0 {
			r.d.errorf(CodeEffect, p, "curves takes master, red, green or blue")
		}
		return Grade{}, false
	}
	var out []Channel
	for _, name := range channels {
		v, set := fields[name]
		if !set {
			continue
		}
		list, _ := v.([]any)
		points := make([][2]float64, 0, len(list))
		for _, item := range list {
			pair, _ := item.([]any)
			if len(pair) != 2 {
				break
			}
			x, xok := number(pair[0])
			y, yok := number(pair[1])
			if !xok || !yok || x < 0 || x > 1 || y < 0 || y > 1 ||
				len(points) > 0 && int(x*curveSteps) <= int(points[len(points)-1][0]*curveSteps) {
				break
			}
			points = append(points, [2]float64{x, y})
		}
		if len(list) < 2 || len(points) != len(list) {
			r.d.errorf(CodeEffect, p.child(name), "write two or more [in, out] points from 0 to 1, with each `in` rising to a distinct 8-bit index (in times %d, cut to a whole number)", curveSteps)
			return Grade{}, false
		}
		out = append(out, Channel{Name: name, Points: points})
	}
	return Grade{Curves: out}, true
}

func (r *resolver) lut(p fieldPath, fields map[string]any) (Grade, bool) {
	if !r.onlyFields(p, fields, fieldSets["lut"]...) {
		return Grade{}, false
	}
	file, _ := fields["file"].(string)
	if file == "" {
		r.d.errorf(CodeRequired, p.child("file"), "lut takes a `file`, such as a .cube table")
		return Grade{}, false
	}
	if !r.readable(file) {
		r.d.errorf(CodeMediaFile, p.child("file"), "lookup table %s is not a readable file", file)
		return Grade{}, false
	}
	if strings.EqualFold(filepath.Ext(file), ".cube") && !r.cubeHasTable(file) {
		r.d.errorf(CodeMediaFile, p.child("file"), "lookup table %s has no line starting with LUT_3D_SIZE, so FFmpeg reads no 3D table from it", file)
		return Grade{}, false
	}
	clean := filepath.Clean(file)
	path := file
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.dir, path)
	}
	r.opened(clean, path)
	return Grade{LUT: clean}, true
}

// cubeHasTable reports whether lut3d, which reads 511 bytes at most at a time up to a newline, finds a piece starting
// with LUT_3D_SIZE in the .cube file; without one it reads no table. A file it cannot read through counts as having one.
func (r *resolver) cubeHasTable(file string) bool {
	if !filepath.IsAbs(file) {
		file = filepath.Join(r.dir, file)
	}
	f, err := os.Open(file)
	if err != nil {
		return true
	}
	defer func() { _ = f.Close() }()
	for br := bufio.NewReaderSize(f, 511); ; {
		piece, err := br.ReadSlice('\n')
		if strings.HasPrefix(string(piece), "LUT_3D_SIZE") {
			return true
		}
		if err != nil && err != bufio.ErrBufferFull {
			return err != io.EOF
		}
	}
}

// readable reports whether a file named in the project, relative to its directory unless absolute, can be used.
func (r *resolver) readable(file string) bool {
	if !filepath.IsAbs(file) {
		file = filepath.Join(r.dir, file)
	}
	st, err := os.Stat(file)
	return err == nil && st.Mode().IsRegular()
}

// audioEQ reads `audio_eq: {bands: [{type, freq, gain, q}]}`.
func (r *resolver) audioEQ(tl *Timeline, p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	bands, _ := fields["bands"].([]any)
	if !r.onlyFields(p, fields, fieldSets["audio_eq"]...) || len(bands) == 0 || len(bands) > maxBands {
		r.d.errorf(CodeEffect, p, "audio_eq takes bands: a list of 1 to %d", maxBands)
		return false
	}
	if !pc.Audio {
		r.d.errorf(CodeEffect, p, "the clip plays no sound to equalize")
		return false
	}
	ok := true
	for i, item := range bands {
		bp := p.child("bands").index(i)
		m, _ := item.(map[string]any)
		b := Band{Q: 1}
		b.Type, _ = m["type"].(string)
		names := fieldSets["audio_eq.band"][:2]
		if b.Type == "peak" {
			names = fieldSets["audio_eq.band"]
		}
		if (b.Type != "peak" && b.Type != "highpass" && b.Type != "lowpass") || !r.onlyFields(bp, m, names...) {
			r.d.errorf(CodeEffect, bp, "a band has type peak, highpass or lowpass, and freq (peak also gain and q)")
			ok = false
			continue
		}
		for _, f := range []struct {
			name     string
			to       *float64
			lo, hi   float64
			required bool
		}{{"freq", &b.Freq, 20, float64(tl.AudioRate)/2 - 1, true}, {"gain", &b.Gain, -24, 24, b.Type == "peak"},
			{"q", &b.Q, 0.1, 20, false}} {
			v, set := m[f.name]
			if !set && !f.required {
				continue
			}
			n, good := number(v)
			if !good || n < f.lo || n > f.hi {
				r.d.errorf(CodeEffect, bp.child(f.name), "write a number from %g to %g", f.lo, f.hi)
				ok = false
				continue
			}
			*f.to = n
		}
		pc.EQ = append(pc.EQ, b)
	}
	return ok
}

// hum reads a `hum` effect.
func (r *resolver) hum(p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	if !r.onlyFields(p, fields, fieldSets["hum"]...) {
		return false
	}
	h := &Hum{Harmonics: 4, Width: 30}
	f, good := number(fields["freq"])
	if !good || !slices.Contains(HumFreqs, f) {
		r.d.errorf(CodeEffect, p.child("freq"), "write the mains frequency: 50 or 60")
		return false
	}
	h.Freq = int(f)
	if v, set := fields["harmonics"]; set {
		n, good := number(v)
		if !good || n != math.Trunc(n) || n < 1 || n > MaxHumHarmonics {
			r.d.errorf(CodeEffect, p.child("harmonics"), "write a whole number from 1 to %d", MaxHumHarmonics)
			return false
		}
		h.Harmonics = int(n)
	}
	if v, set := fields["width"]; set {
		if h.Width, _ = number(v); !(h.Width >= 5 && h.Width <= 100) {
			r.d.errorf(CodeEffect, p.child("width"), "write a Q from 5 to 100")
			return false
		}
	}
	if !pc.Audio {
		r.d.errorf(CodeEffect, p, "the clip plays no sound to clean")
		return false
	}
	pc.Hum = h
	return true
}

// denoise reads a `denoise` effect. The fft method takes a floor; nlm has no noise level to set.
func (r *resolver) denoise(p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	if !r.onlyFields(p, fields, fieldSets["denoise"]...) {
		return false
	}
	method := DenoiseFFT
	if v, set := fields["method"]; set {
		if method, _ = v.(string); !slices.Contains(DenoiseMethods, method) {
			r.d.errorf(CodeEffect, p.child("method"), "write fft or nlm")
			return false
		}
	}
	s, good := number(fields["strength"])
	if !good || s < MinDenoise || s > 1 {
		r.d.errorf(CodeEffect, p.child("strength"), "write a strength from %g to 1", MinDenoise)
		return false
	}
	pc.DenoiseFloor = -50
	if v, set := fields["floor"]; set {
		if method == DenoiseNLM {
			r.d.errorf(CodeEffect, p.child("floor"), "method nlm has no noise level; leave floor out")
			return false
		}
		if pc.DenoiseFloor, good = number(v); !good || pc.DenoiseFloor < -80 || pc.DenoiseFloor > -20 {
			r.d.errorf(CodeEffect, p.child("floor"), "write the noise level in dB, from -80 to -20")
			return false
		}
	}
	if !pc.Audio {
		r.d.errorf(CodeEffect, p, "the clip plays no sound to clean")
		return false
	}
	pc.Denoise, pc.DenoiseMethod = s, method
	return true
}

// clipCompress reads `compress: {threshold, ratio, attack, release, makeup}` of a clip.
func (r *resolver) clipCompress(p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	if !r.onlyFields(p, fields, fieldSets["compress"]...) {
		return false
	}
	if !pc.Audio {
		r.d.errorf(CodeEffect, p, "the clip plays no sound to compress")
		return false
	}
	// The fields are read in the order of CompressLimits, so a bad field is reported the same way on every run.
	vals := map[string]*float64{}
	for _, f := range CompressLimits() {
		v, set := fields[f.Name]
		if !set {
			continue
		}
		n, good := number(v)
		if !good {
			r.d.errorf(CodeEffect, p.child(f.Name), "write %s as a number", f.Name)
			return false
		}
		vals[f.Name] = &n
	}
	pc.Compress = r.placeCompress(p, &CompressSpec{vals["threshold"], vals["ratio"], vals["attack"], vals["release"], vals["makeup"]})
	return pc.Compress != nil
}

// CompressLimit is the accepted range of one compress value. Default is used when the value is left out.
type CompressLimit struct {
	Name     string
	Lo, Hi   float64
	Default  float64
	Required bool
}

// CompressLimits lists the compress values in the order of Compress, so the loader and `dalcy guide` read one table.
func CompressLimits() []CompressLimit {
	return []CompressLimit{{"threshold", -60, 0, 0, true}, {"ratio", 1.1, 20, 0, true}, {"attack", 1, 2000, 20, false},
		{"release", 10, 9000, 250, false}, {"makeup", 0, 36, 0, false}}
}

// placeCompress checks the values of a compress field and fills in the defaults; nil if a value is refused.
func (r *resolver) placeCompress(p fieldPath, s *CompressSpec) *Compress {
	c := &Compress{}
	from := []*float64{s.Threshold, s.Ratio, s.Attack, s.Release, s.Makeup}
	to := []*float64{&c.Threshold, &c.Ratio, &c.Attack, &c.Release, &c.Makeup}
	ok := true
	for i, f := range CompressLimits() {
		*to[i] = f.Default
		switch v := from[i]; {
		case v == nil && f.Required:
			r.d.errorf(CodeRequired, p.child(f.Name), "compress needs %s", f.Name)
			ok = false
		case v == nil:
		case math.IsNaN(*v) || math.IsInf(*v, 0) || *v < f.Lo || *v > f.Hi:
			r.d.errorf(CodeEffect, p.child(f.Name), "write %s from %g to %g", f.Name, f.Lo, f.Hi)
			ok = false
		default:
			*to[i] = *v
		}
	}
	if !ok {
		return nil
	}
	return c
}

// trackCompress reads the `compress` of each track, once all tracks are placed.
func (r *resolver) trackCompress(tp fieldPath, placed []*PlacedTrack) {
	for i, t := range r.file.Tracks {
		if t.Compress == nil || placed[i] == nil {
			continue
		}
		p := tp.index(i).child("compress")
		if !slices.ContainsFunc(placed[i].Clips, func(c *PlacedClip) bool { return c.Audio }) {
			r.d.errorf(CodeEffect, p, "the track plays no sound to compress")
			continue
		}
		placed[i].Compress = r.placeCompress(p, t.Compress)
	}
}
