package compile

import (
	"fmt"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// masked limits one color change to the mask. The change is made by apply, which reads the pad it is given and returns
// the pad that carries the changed picture; name labels every pad made here. The result is the changed picture where the
// matte is 1 and the picture as it was where it is 0. gate, if not empty, is a timeline expression that says when the
// merge happens at all.
//
// first is the clip frame of the picture's first frame, which the keys of a window are counted from, and frames how many
// frames the picture holds, which a matte file is cut to. matteStart is the
// program frame where a layer's first matte frame takes effect.
//
// native is the format the picture has when it arrives. The merge is done in format, the one the picture is kept in (4:2:0 for a clip, which is padded and encoded in it;
// 4:4:4 for a layer), so the samples the matte leaves out are not resampled and come out as they went in. A gray matte
// holds one plane, and maskedmerge reads the chroma planes of a YUV matte as they are, so the matte is copied to every
// plane, at half size for 4:2:0 chroma.
func (g *graph) masked(m *project.Mask, from, name, native, format, gate string, first, frames, matteStart int, apply func(from string) string) string {
	planes := 3
	if strings.HasPrefix(format, "yuva") {
		planes = 4
	}
	half := strings.HasSuffix(format, "420p")
	// The picture's own format is set before the split, which hands every branch one format: left to FFmpeg it would pick
	// the one a branch wants, and the picture that is to stay as it is would be converted to it and back. The branches
	// then convert for themselves, and the qualifier reads the picture at its full resolution.
	g.chain("[%s]format=%s,split=3[%s_o][%s_i][%s_s]", from, native, name, name, name)
	g.chain("[%s_o]format=%s[%s_a]", name, format, name)
	changed := apply(name + "_i")
	g.chain("[%s]format=%s[%s_b]", changed, format, name)
	var pads, merged strings.Builder
	for i := range planes {
		fmt.Fprintf(&pads, "[%s_m%d]", name, i)
		if half && (i == 1 || i == 2) {
			g.chain("[%s_m%d]scale=iw/2:ih/2:flags=area[%s_h%d]", name, i, name, i)
			fmt.Fprintf(&merged, "[%s_h%d]", name, i)
			continue
		}
		fmt.Fprintf(&merged, "[%s_m%d]", name, i)
	}
	if m.Matte != nil {
		// The matte file is scaled to the picture, which is read only for its size.
		g.matteSource(m, name+"_f", first, frames)
		matte := name + "_f"
		if matteStart > 0 {
			// maskedmerge needs a mask from frame zero. The layer gate ignores
			// these clones until the first real matte frame meets the layer.
			g.chain("[%s]tpad=start=%d:start_mode=clone[%s_t]", matte, matteStart, name)
			matte = name + "_t"
		}
		// scale2ref would need a nullsink for the picture it passes on. When a preview range then ends before the matte
		// file does, only its matte output is closed, and FFmpeg 9.1 loops forever asking the open one to end the matte.
		// scale has the one output.
		g.chain("[%s][%s_s]scale=w=rw:h=rh:flags=bicubic[%s_g]", matte, name, name)
		g.chain("[%s_g]split=%d%s", name, planes, pads.String())
	} else {
		// A qualifier reads the color of the picture as it was; a window needs only its size.
		source := "format=gray,geq=lum='%s'"
		if m.Qualifier != nil {
			source = "format=gbrp,geq=r=0:g='%s':b=0,extractplanes=g"
		}
		g.chain("[%s_s]"+source+",split=%d%s", name, g.matte(m, first), planes, pads.String())
	}
	layout := "0x001020"
	if planes == 4 {
		layout = "0x00102030"
	}
	g.chain("%smergeplanes=%s:%s[%s_m]", merged.String(), layout, format, name)
	if gate != "" {
		gate = "=enable='" + gate + "'"
	}
	g.chain("[%s_a][%s_b][%s_m]maskedmerge%s[%s]", name, name, name, gate, name)
	return name
}

// matte writes the expression for the matte of the mask, from 0 to 255, at each pixel of the picture. The qualifier
// and the window multiply.
func (g *graph) matte(m *project.Mask, first int) string {
	var setup, terms []string
	if q := m.Qualifier; q != nil {
		s, t := qualifierTerm(q)
		setup, terms = append(setup, s), append(terms, t)
	}
	if w := m.Window; w != nil {
		s, t := g.windowTerm(w, first)
		setup, terms = append(setup, s), append(terms, t)
	}
	matte := "1"
	if len(terms) > 0 {
		matte = strings.Join(terms, "*")
	}
	if m.Invert {
		matte = "1-" + matte
	}
	return fmt.Sprintf("%s255*(%s)", strings.Join(setup, ""), matte)
}

// windowTerm returns the setup and the term of the window. The picture is centred in the output picture, with its
// position rounded down to an even pixel, as the pad does with 4:2:0, so a window is placed from the output's size,
// which is the picture's own unless bars are added around it later. A window that does not move is written with its
// numbers; one that does stores its box, a curve of the clip's frames, in ld(2) to ld(5) for every pixel, because geq
// has no step that runs once for a frame.
func (g *graph) windowTerm(w *project.Window, first int) (string, string) {
	// ld(0) and ld(1) are the pixel's centre in the output picture.
	setup := fmt.Sprintf("st(0,X+0.5+2*trunc((%d-W)/4));st(1,Y+0.5+2*trunc((%d-H)/4));", g.tl.Width, g.tl.Height)
	// left, right, top and bottom are the edges, cx and cy the centre, a and b the half sides.
	var left, right, top, bottom, cx, cy, a, b, aa, bb string
	if w.Keyed() {
		at := fmt.Sprintf("(round(T*%d)+%d)", g.tl.FPS, first)
		// The centre and half sides, so that four slots are enough; ld(2) to ld(8) are the qualifier's, which a keyed
		// window does not go with, since an expression has only ten.
		setup += fmt.Sprintf("st(2,%s+(%s)/2);st(3,%s+(%s)/2);st(4,(%s)/2);st(5,(%s)/2);", formula(w.X, at), formula(w.W, at),
			formula(w.Y, at), formula(w.H, at), formula(w.W, at), formula(w.H, at))
		left, right, top, bottom = "(ld(2)-ld(4))", "(ld(2)+ld(4))", "(ld(3)-ld(5))", "(ld(3)+ld(5))"
		cx, cy, a, b, aa, bb = "ld(2)", "ld(3)", "ld(4)", "ld(5)", "(ld(4)*ld(4))", "(ld(5)*ld(5))"
	} else {
		x, y, bw, bh := w.Box(0)
		f := func(v float64) string { return fmt.Sprintf("%g", v) }
		left, right, top, bottom = f(x), f(x+bw), f(y), f(y+bh)
		cx, cy, a, b, aa, bb = f(x+bw/2), f(y+bh/2), f(bw/2), f(bh/2), f(bw*bw/4), f(bh*bh/4)
	}
	var depth string // how many pixels inside the edge the pixel lies
	if w.Ellipse {
		// The distance to the edge, in pixels, is about (1 - r) / |grad r| for the normalized radius r.
		radius := fmt.Sprintf("hypot((ld(0)-%s)/%s,(ld(1)-%s)/%s)", cx, a, cy, b)
		slope := fmt.Sprintf("hypot((ld(0)-%s)/%s,(ld(1)-%s)/%s)", cx, aa, cy, bb)
		depth = fmt.Sprintf("(1-%[1]s)*max(%[1]s,0.000001)/max(%[2]s,0.000000001)", radius, slope)
	} else {
		depth = fmt.Sprintf("min(min(ld(0)-%s,%s-ld(0)),min(ld(1)-%s,%s-ld(1)))", left, right, top, bottom)
	}
	if w.Feather > 0 {
		return setup, fmt.Sprintf("clip((%s)/%g,0,1)", depth, w.Feather)
	}
	return setup, fmt.Sprintf("gt(%s,0)", depth)
}

// qualifierTerm returns the setup and the term of the qualifier. ld(2) to ld(4) are the pixel's red, green and blue
// from 0 to 255, ld(5) and ld(6) the largest and smallest of them, ld(7) their difference and ld(8) the hue.
func qualifierTerm(q *project.Qualifier) (string, string) {
	setup := "st(2,r(X,Y));st(3,g(X,Y));st(4,b(X,Y));st(5,max(ld(2),max(ld(3),ld(4))));" +
		"st(6,min(ld(2),min(ld(3),ld(4))));st(7,ld(5)-ld(6));" +
		"st(8,60*if(eq(ld(5),ld(2)),mod((ld(3)-ld(4))/max(ld(7),1)+6,6)," +
		"if(eq(ld(5),ld(3)),(ld(4)-ld(2))/max(ld(7),1)+2,(ld(2)-ld(3))/max(ld(7),1)+4)));"
	var terms []string
	if h := q.Hue; h.Set {
		hi := h.Hi
		if hi < h.Lo {
			hi += 360
		}
		// The distance from the middle of the arc, round the circle, less half its width.
		dist := fmt.Sprintf("max(0,abs(mod(ld(8)-%g+900,360)-180)-%g)", (h.Lo+hi)/2, (hi-h.Lo)/2)
		terms = append(terms, member(dist, q.Soft*360))
	}
	for _, a := range []struct {
		r project.Range
		v string
	}{{q.Sat, "ld(7)/max(ld(5),1)"}, {q.Luma, "(0.2126*ld(2)+0.7152*ld(3)+0.0722*ld(4))/255"}} {
		if a.r.Set {
			terms = append(terms, member(fmt.Sprintf("max(0,max(%g-(%s),(%s)-%g))", a.r.Lo, a.v, a.v, a.r.Hi), q.Soft))
		}
	}
	return setup, strings.Join(terms, "*")
}

// member writes how much a pixel at a distance outside a range belongs to it: all of it inside, none at soft away.
func member(dist string, soft float64) string {
	if soft > 0 {
		return fmt.Sprintf("clip(1-(%s)/%g,0,1)", dist, soft)
	}
	return fmt.Sprintf("lte(%s,0)", dist)
}

// WindowMatte returns the filter graph, from a picture of the output's size, that draws the matte of window w at a
// frame of its clip, from 0 to 255 in gray: the expression the render uses, for verify to measure.
func WindowMatte(tl *project.Timeline, w *project.Window, frame int) string {
	g := &graph{tl: tl}
	return fmt.Sprintf("color=c=black:s=%dx%d:r=%d,format=gray,geq=lum='%s',trim=end_frame=1",
		tl.Width, tl.Height, tl.FPS, g.matte(&project.Mask{Window: w}, frame))
}
