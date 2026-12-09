package compile

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// grade applies the clip's color changes to the pad `from` and returns the pad that carries the result. first and
// frames say which of the clip's frames the pad holds. With keepAlpha the picture's transparency is kept.
func (g *graph) grade(c *project.PlacedClip, from, label string, first, frames int, keepAlpha bool) string {
	masked := slices.ContainsFunc(c.Grades, func(gr project.Grade) bool { return gr.Mask != nil })
	// native is the format the pad is in, so that a mask does not convert the picture it leaves as it is: the source's own
	// at first, 4:2:0 after a mask, and full resolution after a change that is not masked.
	native := sourceFormat(c, keepAlpha)
	for i, gr := range c.Grades {
		name := fmt.Sprintf("%s_g%d", label, i)
		if gr.Mask == nil {
			from = g.change(gr, from, name, first, frames, keepAlpha)
			native = "yuv444p"
			if keepAlpha {
				native = "yuva444p"
			}
			continue
		}
		format := "yuv420p"
		if keepAlpha {
			format = "yuva420p"
		}
		from = g.masked(gr.Mask, from, name, native, format, "", func(in string) string {
			return g.change(gr, in, name+"_c", first, frames, keepAlpha)
		})
		native = format
	}
	if masked {
		// A grade after a mask may leave full-resolution color, which the pad would place on any pixel; 4:2:0, which
		// the matte is placed for, places it on an even one.
		format := "yuv420p"
		if keepAlpha {
			format = "yuva420p"
		}
		g.chain("[%s]format=%s[%s_f]", from, format, label)
		return label + "_f"
	}
	return from
}

// change applies one color change to the pad `from` and returns the pad that carries the result.
func (g *graph) change(gr project.Grade, from, name string, first, frames int, keepAlpha bool) string {
	var chain strings.Builder
	switch {
	case gr.LUT != "":
		fmt.Fprintf(&chain, "lut3d=file=%s", escape(gr.LUT))
	case gr.Curves != nil:
		// The curve's own depth would follow the source; check counts on 8 bits.
		chain.WriteString("format=gbrap,curves=")
		for j, ch := range gr.Curves {
			points := make([]string, len(ch.Points))
			for k, p := range ch.Points {
				points[k] = fmt.Sprintf("%g/%g", p[0], p[1])
			}
			if j > 0 {
				chain.WriteByte(':')
			}
			fmt.Fprintf(&chain, "%s='%s'", ch.Name, strings.Join(points, " "))
		}
	default:
		return g.color(gr.Color, from, name, first, frames, keepAlpha)
	}
	g.chain("[%s]%s[%s]", from, chain.String(), name)
	return name
}

// color applies one `color` effect. exposure and colortemperature take numbers, which are sent to them frame by
// frame; eq takes expressions.
func (g *graph) color(c *project.Color, from, name string, first, frames int, keepAlpha bool) string {
	var chain strings.Builder
	if len(c.Exposure) > 0 {
		g.sent(&chain, "exposure@"+name, "exposure", frames, func(n int) float64 { return c.Exposure.At(float64(first + n)) })
	}
	if len(c.Temperature) > 0 {
		g.sent(&chain, "colortemperature@"+name, "temperature", frames,
			func(n int) float64 { return c.Temperature.At(float64(first + n)) })
	}
	var eq []string
	at := fmt.Sprintf("(round(t*%d)+%d)", g.tl.FPS, first)
	for _, o := range []struct {
		name  string
		curve project.Curve
	}{{"contrast", c.Contrast}, {"saturation", c.Saturation}, {"gamma", c.Gamma}} {
		if len(o.curve) > 0 {
			eq = append(eq, fmt.Sprintf("%s='%s'", o.name, formula(o.curve, at)))
		}
	}
	if len(eq) == 0 {
		g.chain("[%s]%s[%s]", from, strings.TrimSuffix(chain.String(), ","), name)
		return name
	}
	tone := "format=yuv444p,eq=eval=frame:" + strings.Join(eq, ":")
	if !keepAlpha {
		g.chain("[%s]%s%s[%s]", from, chain.String(), tone, name)
		return name
	}
	// eq has no alpha, so the alpha is set aside and put back.
	g.chain("[%s]%sformat=yuva444p,split[%s_c][%s_a]", from, chain.String(), name, name)
	g.chain("[%s_a]alphaextract[%s_m]", name, name)
	g.chain("[%s_c]%s[%s_e]", name, tone, name)
	g.chain("[%s_e][%s_m]alphamerge[%s]", name, name, name)
	return name
}

// escape writes a file name or a text as a filter option value. It is escaped twice: once for the option list and
// once for the filter graph around it. Spaces are escaped too, or those at either end would be dropped.
func Escape(value string) string { return escape(value) }

func escape(value string) string {
	quote := func(s, special string) string {
		var out strings.Builder
		for _, r := range s {
			if strings.ContainsRune(special, r) {
				out.WriteByte('\\')
			}
			out.WriteRune(r)
		}
		return out.String()
	}
	const space = " \t\r\n"
	return quote(quote(value, `\':`+space), `\'[],;`+space)
}

// sourceFormat is the format of a clip's picture as it comes from the source, with an alpha plane if keepAlpha, at the
// source's own chroma resolution.
func sourceFormat(c *project.PlacedClip, keepAlpha bool) string {
	pix := "yuv420p"
	if c.Info != nil && c.Info.Video != nil && c.Info.Video.PixFmt != "" {
		pix = c.Info.Video.PixFmt
	}
	if !keepAlpha {
		return pix
	}
	switch {
	case strings.Contains(pix, "420"):
		return "yuva420p"
	case strings.Contains(pix, "422"):
		return "yuva422p"
	}
	// 4:4:4, and RGB, whose color is full resolution.
	return "yuva444p"
}
