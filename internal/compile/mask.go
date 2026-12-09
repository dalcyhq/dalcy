package compile

import (
	"fmt"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// masked limits one color change to the mask. The change is made by apply, which reads the pad it is given and returns
// the pad that carries the changed picture; name labels every pad made here. The result is the changed picture where the
// matte is 1 and the picture as it was where it is 0. align is the multiple of pixels that the picture's position in
// the output is rounded down to when it is padded: 2 for a 4:2:0 picture and 1 for RGB.
//
// The merge is done in 4:2:0, the format the picture is padded and encoded in, so the samples the matte leaves out are
// not resampled and come out as they went in. A gray matte holds one plane, and maskedmerge reads the chroma planes
// of a YUV matte as they are, so the matte is copied to every plane, at half size for chroma.
func (g *graph) masked(m *project.Mask, from, name string, keepAlpha bool, align int, apply func(from string) string) string {
	format, layout, copies := "yuv420p", "0x001020", []string{"_y", "_u", "_v"}
	if keepAlpha {
		format, layout, copies = "yuva420p", "0x00102030", []string{"_y", "_u", "_v", "_a"}
	}
	// The format is set before the split, which hands every branch one format: left to FFmpeg it would pick the one
	// the change wants, and the picture that is to stay as it is would be converted to it and back.
	g.chain("[%s]format=%s,split=3[%s_a][%s_i][%s_s]", from, format, name, name, name)
	changed := apply(name + "_i")
	g.chain("[%s]format=%s[%s_b]", changed, format, name)
	var pads, halves strings.Builder
	for i, c := range copies {
		fmt.Fprintf(&pads, "[%s_m%s]", name, c)
		if i == 1 || i == 2 {
			fmt.Fprintf(&halves, "[%s_h%s]", name, c)
			continue
		}
		fmt.Fprintf(&halves, "[%s_m%s]", name, c)
	}
	g.chain("[%s_s]format=gray,geq=lum='%s',split=%d%s", name, g.matte(m, align), len(copies), pads.String())
	for _, c := range copies[1:3] {
		g.chain("[%s_m%s]scale=iw/2:ih/2:flags=area[%s_h%s]", name, c, name, c)
	}
	g.chain("%smergeplanes=%s:%s[%s_m]", halves.String(), layout, format, name)
	g.chain("[%s_a][%s_b][%s_m]maskedmerge[%s]", name, name, name, name)
	return name
}

// matte writes the expression for the matte of the mask, from 0 to 255, at each pixel of the picture. The picture is
// centred in the output picture, with its position rounded down to a multiple of align, so a window is placed from the
// output's size, which is the picture's own unless bars are added around it later.
func (g *graph) matte(m *project.Mask, align int) string {
	w := m.Window
	x, y, bw, bh := float64(w.X), float64(w.Y), float64(w.W), float64(w.H)
	// ld(0) and ld(1) are the pixel's centre in the output picture.
	at := fmt.Sprintf("st(0,X+0.5+%[3]d*trunc((%[1]d-W)/%[4]d));st(1,Y+0.5+%[3]d*trunc((%[2]d-H)/%[4]d));",
		g.tl.Width, g.tl.Height, align, 2*align)
	var depth string // how many pixels inside the edge the pixel lies
	if w.Ellipse {
		// The distance to the edge, in pixels, is about (1 - r) / |grad r| for the normalized radius r.
		a, b := bw/2, bh/2
		radius := fmt.Sprintf("hypot((ld(0)-%g)/%g,(ld(1)-%g)/%g)", x+a, a, y+b, b)
		slope := fmt.Sprintf("hypot((ld(0)-%g)/%g,(ld(1)-%g)/%g)", x+a, a*a, y+b, b*b)
		depth = fmt.Sprintf("(1-%[1]s)*max(%[1]s,0.000001)/max(%[2]s,0.000000001)", radius, slope)
	} else {
		depth = fmt.Sprintf("min(min(ld(0)-%g,%g-ld(0)),min(ld(1)-%g,%g-ld(1)))", x, x+bw, y, y+bh)
	}
	inside := fmt.Sprintf("gt(%s,0)", depth)
	if w.Feather > 0 {
		inside = fmt.Sprintf("clip((%s)/%g,0,1)", depth, w.Feather)
	}
	if m.Invert {
		inside = "1-" + inside
	}
	return fmt.Sprintf("%s255*(%s)", at, inside)
}
