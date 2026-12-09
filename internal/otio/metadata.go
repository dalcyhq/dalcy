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
		speed := "ramp"
		if c.Retime.P != 0 {
			speed = fmt.Sprintf("%d/%d", c.Retime.P, c.Retime.Q)
		}
		set("speed", speed)
	}
	if len(c.Volume) > 0 {
		set("volume_db", c.Volume)
	}
	var effects []map[string]any
	add := func(name string, params map[string]any) {
		params["effect"] = name
		effects = append(effects, params)
	}
	// The parsed settings are written as they are, so that no field can be left out.
	for _, g := range c.Grades {
		add(gradeName(g), map[string]any{"grade": g})
	}
	if c.Transformed() {
		add("transform", map[string]any{"x": c.X, "y": c.Y, "scale": c.Scale, "rotate": c.Rotate})
	}
	if c.Key != nil {
		name := "chroma_key"
		if c.Key.Luma {
			name = "luma_key"
		}
		add(name, map[string]any{"key": c.Key})
	}
	if len(c.Opacity) > 0 {
		add("opacity", map[string]any{"value": c.Opacity})
	}
	if c.FadeIn > 0 {
		add("fade_in", map[string]any{"frames": c.FadeIn})
	}
	if c.FadeOut > 0 {
		add("fade_out", map[string]any{"frames": c.FadeOut})
	}
	for _, e := range c.EQ {
		add("audio_eq", map[string]any{"band": e})
	}
	if c.Denoise > 0 {
		add("denoise", map[string]any{"strength": c.Denoise, "floor_db": c.DenoiseFloor})
	}
	if s := c.Stabilize; s != nil {
		add("stabilize", map[string]any{"settings": s})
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
