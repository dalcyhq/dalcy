package compile

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// programPicture puts the window's frames of the program on the pad named label: the picture the tracks compose, with
// each op applied in order to the result of the one before it.
func (g *graph) programPicture(w Window, label string) {
	c := g.tl.Captions
	if c == nil {
		g.programBase(w, label)
		return
	}
	// The captions are timed in the program, so the window's frames are shifted back to their program time first, by
	// whole ticks of the output frame grid: a time in seconds can round a frame onto its neighbour's timestamp.
	g.programBase(w, label+"_c")
	rgb := strings.TrimPrefix(c.Color, "#")
	// libass sizes an SRT in a script that is 288 units high, whatever the picture is; pixels are converted to it.
	unit := func(px int) float64 { return float64(px) * 288 / float64(g.tl.Height) }
	font := ""
	if c.Font != "" {
		font = "FontName=" + c.Font + ","
	}
	g.chain("[%s_c]settb=1/%d,setpts=PTS+%d,subtitles=filename=%s:force_style='%sFontSize=%.2f,MarginV=%.2f,Outline=%.2f,"+
		"PrimaryColour=&H%s%s%s&',setpts=PTS-STARTPTS[%s]", label, g.tl.FPS, w.From, escape(c.File), font,
		unit(c.Size), unit(c.Margin), unit(c.Size)/16, rgb[4:], rgb[2:4], rgb[:2], label)
}

func (g *graph) programBase(w Window, label string) {
	tl := g.tl
	if !tl.HasProgramOps() {
		g.picture(w, label)
		return
	}
	// Ops count frames from the start of the program, so all of it is composed before the window is taken.
	frames := tl.BaseFrames()
	g.picture(Window{To: frames}, "base")
	at := "base"
	// Layers work on full-resolution color, so a rectangle may start on any pixel. Color is copied up and picked back
	// down, not filtered, so what no layer touches comes out as it went in. A program of cuts alone is not converted.
	layers := slices.ContainsFunc(tl.Steps, func(s project.Step) bool { return s.Layer != nil })
	if layers {
		g.chain("[base]scale=flags=neighbor,format=yuv444p[e]")
		at = "e"
	}
	// Cuts change the mapping between a layer's frame numbers and the output window.
	cutFree := !slices.ContainsFunc(tl.Steps, func(s project.Step) bool {
		return s.Layer == nil && s.LevelClip == nil
	})
	for i, s := range tl.Steps {
		next := fmt.Sprintf("e%d", i)
		switch {
		case s.LevelClip != nil:
			continue // already applied while composing the base
		case s.Layer != nil:
			expired := w.From > 0 && s.To <= w.From
			future := w.To < frames && s.From >= w.To
			if cutFree && (expired || future) && externalMatteMosaic(s.Layer) {
				continue
			}
			g.layer(at, next, s)
		case s.From >= frames:
			continue // the cut is in sound that runs past the picture
		default:
			g.cut(at, next, false, s.From, min(s.To, frames), frames, func(from, to int) string {
				return fmt.Sprintf("trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS", from, to)
			})
			g.chain("[%s_j]settb=1/%d,setpts=N[%s]", next, tl.FPS, next)
			frames -= min(s.To, frames) - s.From
		}
		at = next
	}
	back := ""
	if layers {
		back = ",scale=flags=neighbor,format=yuv420p"
	}
	g.chain("[%s]trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS%s[%s]", at, w.From, w.To, back, label)
}

func externalMatteMosaic(layer *project.Layer) bool {
	return len(layer.Effects) > 0 && !slices.ContainsFunc(layer.Effects, func(e project.LayerEffect) bool {
		return e.Mosaic == 0 || e.Mask == nil || e.Mask.Matte == nil
	})
}

// programSound puts the window's samples of the program on the pad named label. Layers leave the sound as it is.
func (g *graph) programSound(w Window, label string) {
	tl := g.tl
	if !tl.HasProgramOps() {
		g.sound(w, label)
		return
	}
	sample := func(frame int) int64 { return SampleAt(frame, tl.FPS, tl.AudioRate) }
	frames := tl.BaseSoundFrames()
	g.sound(Window{To: frames}, "basea")
	at := "basea"
	for i, s := range tl.Steps {
		if s.Layer != nil || s.LevelClip != nil {
			continue
		}
		next := fmt.Sprintf("ea%d", i)
		g.cut(at, next, true, s.From, s.To, frames, func(from, to int) string {
			return fmt.Sprintf("atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS", sample(from), sample(to))
		})
		frames -= s.To - s.From
		// Rounding may leave a sample over or short; every step has exactly the samples of its frames.
		g.chain("[%s_j]apad=whole_len=%d,atrim=end_sample=%d[%s]", next, sample(frames), sample(frames), next)
		at = next
	}
	g.chain("[%s]atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS[%s]", at, sample(w.From), sample(w.To), label)
}

// cut removes [from, to) from the stream of the given length on pad in, leaving the result on the pad out_j. trim
// writes the filter that keeps one part.
func (g *graph) cut(in, out string, sound bool, from, to, length int, trim func(from, to int) string) {
	switch {
	case from == 0:
		g.chain("[%s]%s[%s_j]", in, trim(to, length), out)
	case to == length:
		g.chain("[%s]%s[%s_j]", in, trim(0, from), out)
	default:
		split, video := "split", 1
		if sound {
			split, video = "asplit", 0
		}
		g.chain("[%s]%s[%s_l][%s_r]", in, split, out, out)
		g.chain("[%s_l]%s[%s_h]", out, trim(0, from), out)
		g.chain("[%s_r]%s[%s_t]", out, trim(to, length), out)
		g.chain("[%s_h][%s_t]concat=n=2:v=%d:a=%d[%s_j]", out, out, video, 1-video, out)
	}
}

// layer applies the color changes of a `layer.add` step to the pad `at` and leaves the result on the pad `next`. The
// layer is in effect on the frames the step covers, and in its rectangle if it has one.
func (g *graph) layer(at, next string, s project.Step) {
	gate := fmt.Sprintf("gte(n,%d)*lt(n,%d)", s.From, s.To)
	rc := s.Layer.Rect
	if !rc.Empty() {
		// A rectangle is cut out, changed and put back in place while the layer is on. No effect of it has a mask.
		g.chain("[%s]split[%s_a][%s_b]", at, next, next)
		g.chain("[%s_b]crop=%d:%d:%d:%d:exact=1[%s_p0]", next, rc.Dx(), rc.Dy(), rc.Min.X, rc.Min.Y, next)
		patch := next + "_p0"
		for i, e := range s.Layer.Effects {
			out := fmt.Sprintf("%s_p%d", next, i+1)
			if e.Color != nil {
				g.chain("[%s]%s[%s]", patch, eq(e.Color, ""), out)
			} else {
				out = g.change(e.Grade(), patch, out, 0, 0, false)
			}
			patch = out
		}
		g.chain("[%s_a][%s]overlay=%d:%d:format=yuv444:enable='%s'[%s]", next, patch, rc.Min.X, rc.Min.Y, gate, next)
		return
	}
	from := at
	for i, e := range s.Layer.Effects {
		name := fmt.Sprintf("%s_%d", next, i)
		if e.Color != nil && e.Mask == nil {
			g.chain("[%s]%s[%s]", from, eq(e.Color, ":enable='"+gate+"'"), name)
			from = name
			continue
		}
		mask := e.Mask
		if mask == nil {
			mask = &project.Mask{}
		}
		from = g.masked(mask, from, name, "yuv444p", "yuv444p", gate, 0, s.To-s.From, func(in string) string {
			if e.Color != nil {
				g.chain("[%s]%s[%s_c]", in, eq(e.Color, ""), name)
				return name + "_c"
			}
			if e.Mosaic > 0 && mask.Matte != nil {
				// Skip block averaging on frames the merge leaves unchanged. The matte keeps its own clock.
				return g.pixelize(in, name+"_c", e.Mosaic, gate)
			}
			return g.change(e.Grade(), in, name+"_c", 0, 0, false)
		})
	}
	g.chain("[%s]null[%s]", from, next)
}

// eq writes the filter for a layer's constant color change; gate is an option that says when it applies, or empty.
func eq(c *project.LayerColor, gate string) string {
	return fmt.Sprintf("eq=contrast=%g:gamma=%g:saturation=%g%s", c.Contrast, c.Gamma, c.Saturation, gate)
}
