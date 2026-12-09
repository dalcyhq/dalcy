package compile

import (
	"fmt"

	"github.com/dalcyhq/dalcy/internal/project"
)

// masked limits one color change to the mask. The change is made by apply, which reads the pad it is given and returns
// the pad that carries the changed picture; name labels every pad made here. The result is the changed picture where the
// matte is 1 and the picture as it was where it is 0.
//
// The merge is done on full-resolution YUV planes. A gray matte holds one plane, and maskedmerge reads the chroma
// planes of a YUV matte as they are, so the matte is copied to every plane. Merging in RGB would also round trip the
// part the mask leaves alone, and change it.
func (g *graph) masked(m *project.Mask, from, name string, keepAlpha bool, apply func(from string) string) string {
	g.chain("[%s]split=3[%s_o][%s_i][%s_s]", from, name, name, name)
	changed := apply(name + "_i")
	format, planes, layout := "yuv444p", 3, "0x001020"
	if keepAlpha {
		format, planes, layout = "yuva444p", 4, "0x00102030"
	}
	g.chain("[%s_o]format=%s[%s_a]", name, format, name)
	g.chain("[%s]format=%s[%s_b]", changed, format, name)
	copies := ""
	for i := range planes {
		copies += fmt.Sprintf("[%s_m%d]", name, i)
	}
	g.chain("[%s_s]format=gray,geq=lum='%s',split=%d%s", name, g.matte(m), planes, copies)
	g.chain("%smergeplanes=%s:%s[%s_m]", copies, layout, format, name)
	g.chain("[%s_a][%s_b][%s_m]maskedmerge[%s]", name, name, name, name)
	return name
}

// matte writes the expression for the matte of the mask, from 0 to 255, at each pixel of the picture. The picture is
// centred in the output picture, so a window is placed from the output's size, which is the picture's own unless bars
// are added around it later.
func (g *graph) matte(m *project.Mask) string {
	w := m.Window
	x, y, bw, bh := float64(w.X), float64(w.Y), float64(w.W), float64(w.H)
	// ld(0) and ld(1) are the pixel's centre in the output picture.
	at := fmt.Sprintf("st(0,X+0.5+trunc((%d-W)/2));st(1,Y+0.5+trunc((%d-H)/2));", g.tl.Width, g.tl.Height)
	var depth string // how many pixels inside the edge the pixel lies
	if w.Ellipse {
		radius := fmt.Sprintf("hypot((ld(0)-%g)/%g,(ld(1)-%g)/%g)", x+bw/2, bw/2, y+bh/2, bh/2)
		depth = fmt.Sprintf("(1-%s)*%g", radius, min(bw, bh)/2)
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
