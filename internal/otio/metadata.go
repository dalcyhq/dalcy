package otio

import (
	"fmt"

	"github.com/dalcyhq/dalcy/internal/project"
)

// part says which half of a clip an OTIO clip stands for: its picture, or its sound.
type part int

const (
	picture part = iota
	sound
)

// clipMetadata returns what dalcy keeps of a clip under metadata.dalcy, and the names of the settings among it that
// OTIO could carry only as effects and that the export therefore leaves unexpressed. A picture clip keeps the picture
// settings and, when the clip plays no sound, the sound settings too; a sound clip keeps the sound settings.
func (b *builder) clipMetadata(c *project.PlacedClip, p part) (map[string]any, []string) {
	m := map[string]any{"kind": string(c.Kind)}
	if p == sound {
		m["sound"] = true
	}
	var kept []string
	set := func(name string, v any) {
		m[name] = v
		kept = append(kept, name)
	}
	switch c.Kind {
	case project.ClipText:
		m["text"], m["font"], m["size"], m["color"] = c.Text, c.Font, c.Size, c.Color
		if c.Look.Styled() {
			m["look"] = c.Look
		}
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
	pic, snd := p == picture, p == sound || !c.Audio
	if snd && len(c.Volume) > 0 {
		set("volume_db", c.Volume)
	}
	var effects []map[string]any
	add := func(name string, params map[string]any) {
		params["effect"] = name
		effects = append(effects, params)
	}
	if pic {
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
		if c.ShapeMask != nil {
			add("shape_mask", map[string]any{"mask": c.ShapeMask})
		}
		if len(c.Opacity) > 0 {
			add("opacity", map[string]any{"value": c.Opacity})
		}
		if s := c.Stabilize; s != nil {
			add("stabilize", map[string]any{"settings": s})
		}
		if d := c.VideoDenoise; d != nil {
			add("video_denoise", map[string]any{"settings": d})
		}
	}
	if c.FadeIn > 0 {
		add("fade_in", map[string]any{"frames": c.FadeIn})
	}
	if c.FadeOut > 0 {
		add("fade_out", map[string]any{"frames": c.FadeOut})
	}
	if snd {
		for _, e := range c.EQ {
			add("audio_eq", map[string]any{"band": e})
		}
		if h := c.Hum; h != nil {
			add("hum", map[string]any{"freq": h.Freq, "harmonics": h.Harmonics, "width": h.Width})
		}
		if len(c.Pan) > 0 {
			add("pan", map[string]any{"value": c.Pan})
		}
		if c.Denoise > 0 && c.DenoiseMethod == project.DenoiseNLM {
			add("denoise", map[string]any{"method": c.DenoiseMethod, "strength": c.Denoise})
		} else if c.Denoise > 0 {
			add("denoise", map[string]any{"strength": c.Denoise, "floor_db": c.DenoiseFloor})
		}
	}
	if c.Compress != nil && snd {
		add("compress", map[string]any{"settings": c.Compress})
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

// ops returns the project's ops as they were written, for metadata.dalcy.ops. A layer's frames are those of the
// program at its step, before the later cuts. Each layer adds a warning, since OTIO has no color change to carry it.
func (b *builder) ops() []map[string]any {
	var out []map[string]any
	for _, s := range b.tl.Steps {
		if c := s.LevelClip; c != nil {
			out = append(out, map[string]any{"op": project.OpClipLevel, "id": c.ID, "rotate": c.Level.Rotate})
			b.warn("clip %s: leveling is kept in metadata.dalcy.ops", c.ID)
			continue
		}
		if s.Layer == nil {
			out = append(out, map[string]any{"op": "range.cut", "from": s.From, "to": s.To})
			continue
		}
		l := s.Layer
		op := map[string]any{"op": "layer.add", "id": l.ID, "from": s.From, "to": s.To}
		if !l.Rect.Empty() {
			op["rect"] = map[string]int{"x": l.Rect.Min.X, "y": l.Rect.Min.Y, "w": l.Rect.Dx(), "h": l.Rect.Dy()}
		}
		op["effects"] = l.Effects
		out = append(out, op)
		b.warn("layer %s: its effects are kept in metadata.dalcy.ops, not as OTIO effects", l.ID)
	}
	return out
}

func gradeName(g project.Grade) string {
	switch {
	case g.Color != nil:
		return "color"
	case g.LUT != "":
		return "lut"
	case g.Balance != nil:
		return "balance"
	case g.Vignette != 0:
		return "vignette"
	case g.Blur != nil:
		return "blur"
	case g.Sharpen != nil:
		return "sharpen"
	}
	return "curves"
}
