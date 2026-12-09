package otio

import (
	"fmt"

	"github.com/dalcyhq/dalcy/internal/project"
)

// clipMetadata returns what dalcy keeps of a clip under metadata.dalcy, and the names of the settings among it that
// OTIO could carry only as effects and that the export therefore leaves unexpressed.
func (b *builder) clipMetadata(c *project.PlacedClip) (map[string]any, []string) {
	m := map[string]any{"kind": string(c.Kind)}
	var kept []string
	set := func(name string, v any) {
		m[name] = v
		kept = append(kept, name)
	}
	switch c.Kind {
	case project.ClipText:
		m["text"], m["font"], m["size"], m["color"] = c.Text, c.Font, c.Size, c.Color
	case project.ClipColor:
		m["color"] = c.Color
	}
	if c.Retime != nil {
		set("speed", fmt.Sprintf("%d/%d", c.Retime.P, c.Retime.Q))
	}
	if len(c.Volume) > 0 {
		set("volume_db", curveValue(c.Volume))
	}
	var effects []map[string]any
	add := func(name string, params map[string]any) {
		params["effect"] = name
		effects = append(effects, params)
	}
	for _, g := range c.Grades {
		add(gradeName(g), gradeValues(g))
	}
	if c.Transformed() {
		t := map[string]any{}
		putCurve(t, "x", c.X)
		putCurve(t, "y", c.Y)
		putCurve(t, "scale", c.Scale)
		putCurve(t, "rotate", c.Rotate)
		add("transform", t)
	}
	if len(c.Opacity) > 0 {
		add("opacity", map[string]any{"value": curveValue(c.Opacity)})
	}
	if c.FadeIn > 0 {
		add("fade_in", map[string]any{"frames": c.FadeIn})
	}
	if c.FadeOut > 0 {
		add("fade_out", map[string]any{"frames": c.FadeOut})
	}
	for _, e := range c.EQ {
		add("audio_eq", map[string]any{"type": e.Type, "freq": e.Freq, "gain": e.Gain, "q": e.Q})
	}
	if c.Denoise > 0 {
		add("denoise", map[string]any{"strength": c.Denoise, "floor_db": c.DenoiseFloor})
	}
	if s := c.Stabilize; s != nil {
		add("stabilize", map[string]any{"smoothing_frames": s.Smoothing, "zoom": s.Zoom, "auto_zoom": s.AutoZoom})
	}
	if len(effects) > 0 {
		m["effects"] = effects
		seen := map[string]struct{}{}
		for _, e := range effects {
			name := e["effect"].(string)
			if _, dup := seen[name]; !dup {
				seen[name] = struct{}{}
				kept = append(kept, name)
			}
		}
	}
	return m, kept
}

func gradeName(g project.Grade) string {
	switch {
	case g.Color != nil:
		return "color"
	case g.LUT != "":
		return "lut"
	}
	return "curves"
}

func gradeValues(g project.Grade) map[string]any {
	m := map[string]any{"masked": g.Mask != nil}
	switch {
	case g.Color != nil:
		c := g.Color
		putCurve(m, "exposure", c.Exposure)
		putCurve(m, "contrast", c.Contrast)
		putCurve(m, "saturation", c.Saturation)
		putCurve(m, "gamma", c.Gamma)
		putCurve(m, "temperature", c.Temperature)
	case g.LUT != "":
		m["file"] = g.LUT
	default:
		for _, ch := range g.Curves {
			m[ch.Name] = ch.Points
		}
	}
	return m
}

// putCurve sets m[name] to the curve unless the curve is empty.
func putCurve(m map[string]any, name string, c project.Curve) {
	if len(c) > 0 {
		m[name] = curveValue(c)
	}
}

// curveValue writes a constant as its number and keyframes as a list. c must not be empty.
func curveValue(c project.Curve) any {
	if len(c) == 1 {
		return c[0].Value
	}
	keys := make([]map[string]any, len(c))
	for i, k := range c {
		keys[i] = map[string]any{"frame": k.Frame, "value": k.Value, "ease": k.Ease}
	}
	return keys
}
