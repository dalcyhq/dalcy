package compile

import (
	"fmt"
	"math"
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
		from, native = g.oneGrade(gr, from, fmt.Sprintf("%s_g%d", label, i), native, first, frames, keepAlpha)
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

// oneGrade applies grade gr, inside its mask if it has one, to the pad `from`, which is in format native. It returns the
// pad that carries the result and that pad's format.
func (g *graph) oneGrade(gr project.Grade, from, name, native string, first, frames int, keepAlpha bool) (string, string) {
	if gr.Mask == nil {
		if keepAlpha {
			return g.change(gr, from, name, first, frames, keepAlpha), "yuva444p"
		}
		return g.change(gr, from, name, first, frames, keepAlpha), "yuv444p"
	}
	format := "yuv420p"
	if keepAlpha {
		format = "yuva420p"
	}
	return g.masked(gr.Mask, from, name, native, format, "", first, frames, 0, func(in string) string {
		return g.change(gr, in, name+"_c", first, frames, keepAlpha)
	}), format
}

// GradeFrame returns the filter graph that applies grade gr, with its mask, to one frame of clip c, as the render does:
// the frame comes in on pad [src] fitted to the output size and leaves on pad [graded]. frame is the clip frame it is.
// It also returns the pixel format of [graded], so the frame without the grade can be compared in the same format, and
// the arguments that open the files the graph reads besides the clip, such as a matte: the clip is input 0 and they
// follow it. verify measures an effect through it, so the check and the render share one graph.
func GradeFrame(tl *project.Timeline, c *project.PlacedClip, gr project.Grade, frame int) (string, string, []string) {
	g := &graph{tl: tl, inputs: []input{{clip: c}}}
	out, format := g.oneGrade(gr, "src", "focus", sourceFormat(c, false), frame, 1, false)
	g.chain("[%s]format=%s[graded]", out, format)
	var args []string
	for _, in := range g.inputs[1:] {
		args = append(args, "-i", FileArg(in.matte))
	}
	return g.String(), format, args
}

// change applies one color change to the pad `from` and returns the pad that carries the result.
func (g *graph) change(gr project.Grade, from, name string, first, frames int, keepAlpha bool) string {
	var chain strings.Builder
	switch {
	case gr.Balance != nil:
		chain.WriteString(balanceFilter(gr.Balance, keepAlpha))
	case gr.Vignette != 0:
		return g.vignette(gr.Vignette, from, name, keepAlpha)
	case gr.LUT != "":
		fmt.Fprintf(&chain, "lut3d=file=%s", escape(g.read(gr.LUT)))
	case gr.Blur != nil:
		g.sentAll(&chain, "gblur@"+name, []string{"sigma", "sigmaV"}, frames, func(n int) float64 { return gr.Blur.At(float64(first + n)) })
		g.chain("[%s]%s[%s]", from, strings.TrimSuffix(chain.String(), ","), name)
		return name
	case gr.Sharpen != nil:
		chain.WriteString(FocusFilter(gr, 0))
	case gr.Mosaic > 0:
		return g.pixelize(from, name, gr.Mosaic, "")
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

func (g *graph) pixelize(from, name string, size int, gate string) string {
	if gate != "" {
		gate = ":enable='" + gate + "'"
	}
	g.chain("[%s]pixelize=width=%d:height=%d:mode=avg%s[%s]", from, size, size, gate, name)
	return name
}

// balanceFilter is the filter of a `balance` effect. colorbalance works on RGB, so the picture is converted as `curves`
// is, and only the offsets that are set are written.
func balanceFilter(b *project.Balance, keepAlpha bool) string {
	format := "gbrp"
	if keepAlpha {
		format = "gbrap"
	}
	var opts []string
	for i, zone := range project.BalanceZones {
		for j, color := range project.BalanceColors {
			if o := b.Offsets[i][j]; o != 0 {
				opts = append(opts, fmt.Sprintf("%c%c=%g", color[0], zone[0], o))
			}
		}
	}
	return fmt.Sprintf("format=%s,colorbalance=%s:pl=%d", format, strings.Join(opts, ":"), btoi(b.KeepLightness))
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// VignetteFilter is the filter of a `vignette` effect. A wider lens angle darkens the corners more, and strength 1 is
// 60 degrees, which leaves the corners near black. Dither is off because its random numbers carry on from frame to frame, and a chunked render
// would then differ from a single pass.
func VignetteFilter(strength float64) string {
	return fmt.Sprintf("vignette=angle=%g:dither=0", math.Pi/3*strength)
}

// GradeFilters is the filter text of the balance or vignette of gr, for the checks, or "" for any other grade.
func GradeFilters(gr project.Grade) string {
	switch {
	case gr.Balance != nil:
		return balanceFilter(gr.Balance, false)
	case gr.Vignette != 0:
		return VignetteFilter(gr.Vignette)
	}
	return ""
}

// vignette darkens the corners of the pad `from`. vignette has no alpha plane, so the alpha is set aside and put back,
// as `color` does for eq.
func (g *graph) vignette(strength float64, from, name string, keepAlpha bool) string {
	if !keepAlpha {
		g.chain("[%s]format=yuv444p,%s[%s]", from, VignetteFilter(strength), name)
		return name
	}
	g.chain("[%s]format=yuva444p,split[%s_c][%s_a]", from, name, name)
	g.chain("[%s_a]alphaextract[%s_m]", name, name)
	g.chain("[%s_c]%s[%s_e]", name, VignetteFilter(strength), name)
	g.chain("[%s_e][%s_m]alphamerge[%s]", name, name, name)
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

// FocusFilter writes the filter of a blur or sharpen grade for one clip frame, with the values held as they are at
// that frame. It is empty for any other grade.
func FocusFilter(gr project.Grade, frame int) string {
	switch {
	case gr.Blur != nil:
		v := gr.Blur.At(float64(frame))
		return fmt.Sprintf("gblur=sigma=%g:sigmaV=%g", v, v)
	case gr.Sharpen != nil:
		s := gr.Sharpen
		return fmt.Sprintf("unsharp=lx=%d:ly=%d:la=%g:cx=3:cy=3:ca=0", s.Size, s.Size, s.Amount)
	}
	return ""
}
