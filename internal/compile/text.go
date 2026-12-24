package compile

import (
	"fmt"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// textPiece draws a text clip's letters in the middle of the picture: on black on the first track, and on nothing
// above it.
func (g *graph) textPiece(p piece, base bool, label string) {
	tl, c := g.tl, p.clip
	letters := "0x" + strings.TrimPrefix(c.Color, "#")
	// The clear canvas has the color of what is drawn first at its edge, so soft edges and translucent boxes do not
	// mix with another one.
	canvas, format := titleCanvas(c.Look, letters)+"@0", "yuva420p"
	// clear is whether the canvas is transparent. On black, a translucent bar must blend with it, since the
	// alpha is dropped afterwards.
	clear := true
	// A grade must color only the letters, so graded text on the first track is drawn on nothing and then put on black.
	flatten := ""
	if base {
		format = "yuv420p"
		if len(c.Grades) == 0 {
			canvas, clear = "black", false
		} else {
			flatten = "format=rgba,premultiply=inplace=1,"
		}
	}
	// `fontfile` also takes a fontconfig name with a style; `font` takes only a family.
	font := c.Font
	if project.FontIsFile(font) {
		font = g.read(font)
	}
	x, y, align := "(w-text_w)/2", "(h-text_h)/2", "C"
	look := titleOptions(tl, c.Look, &x, &y, &align)
	g.chain("color=c=%s:s=%dx%d:r=%d,format=rgba,trim=end_frame=%d,setpts=PTS-STARTPTS,setsar=1,"+
		"%sdrawtext=fontfile=%s:fontsize=%d:fontcolor=%s:expansion=none:text=%s%s:text_align=%s:x=%s:y=%s[%s_t]",
		canvas, tl.Width, tl.Height, tl.FPS, p.to-p.from, barFilter(tl, c.Look, clear), escape(font), c.Size, letters, escape(c.Text), look,
		align, x, y, label)
	from := label + "_t"
	if len(c.Grades) > 0 {
		from = g.grade(c, from, label, p.from-c.Start, p.to-p.from, true)
	}
	if base {
		flatten += titleChroma(tl)
	}
	g.chain("[%s]%sformat=%s[%s]", from, flatten, format, label)
}

// chromaLocations are the positions ffprobe names that `scale` also writes, under the same names.
var chromaLocations = map[string]struct{}{"left": {}, "center": {}, "topleft": {}, "top": {}, "bottomleft": {}, "bottom": {}}

// titleChroma returns the `scale` that makes a title on the first track write its chroma samples where the whole
// render writes them, with its trailing comma. FFmpeg gives a conversion without a position the one the graph
// agrees on, and in a whole render that is the position of the first media clip of the track, which joins the title at
// `concat`. A window without that clip must not take another, so the position comes from the whole timeline for
// every window. It is empty, and the conversion is left to FFmpeg, when no clip of the track states a position.
func titleChroma(tl *project.Timeline) string {
	if len(tl.Tracks) == 0 {
		return ""
	}
	for _, c := range tl.Tracks[0].Clips {
		if c.Kind != project.ClipMedia || c.Info == nil || c.Info.Video == nil {
			continue
		}
		if _, ok := chromaLocations[c.Info.Video.ChromaLocation]; ok {
			return "scale=out_chroma_loc=" + c.Info.Video.ChromaLocation + ","
		}
		return ""
	}
	return ""
}

// drawColor writes a `#RRGGBB` or `#RRGGBBAA` color as drawtext reads it.
func drawColor(c string) string {
	return "0x" + strings.TrimPrefix(c, "#")
}

// titleOptions returns the drawtext options for a title's outline, shadow and box, and sets the position
// expressions and the line alignment for its placement. A plain look returns "" and leaves them as they are.
func titleOptions(tl *project.Timeline, l project.TitleLook, x, y, align *string) string {
	if !l.Styled() {
		return ""
	}
	var sb strings.Builder
	if l.OutlineWidth > 0 {
		fmt.Fprintf(&sb, ":borderw=%d:bordercolor=%s", l.OutlineWidth, drawColor(l.OutlineColor))
	}
	if l.ShadowX != 0 || l.ShadowY != 0 {
		fmt.Fprintf(&sb, ":shadowx=%d:shadowy=%d:shadowcolor=%s", l.ShadowX, l.ShadowY, drawColor(l.ShadowColor))
	}
	if l.Box {
		fmt.Fprintf(&sb, ":box=1:boxcolor=%s:boxborderw=%d", drawColor(l.BoxColor), l.BoxPadding)
	}
	if l.Bar != nil {
		barLetters(tl, l, x, y, align)
		return sb.String()
	}
	// Each side keeps its margin clear of everything drawn past the letters. The box and the letters' outline both
	// start at the text, so the reach is the larger of the box padding and the outline plus the shadow offset towards
	// that side. The box position never depends on the shadow unless the shadow reaches past the box.
	side := func(shadow int) int {
		return max(l.BoxPadding*b2i(l.Box), l.OutlineWidth+max(shadow, 0))
	}
	switch l.Horizontal {
	case "left":
		*x, *align = fmt.Sprint(l.Margin+side(-l.ShadowX)), "L"
	case "right":
		*x, *align = fmt.Sprintf("w-text_w-%d", l.Margin+side(l.ShadowX)), "R"
	}
	switch l.Vertical {
	case "top":
		*y = fmt.Sprint(l.Margin + side(-l.ShadowY))
	case "bottom":
		*y = fmt.Sprintf("h-text_h-%d", l.Margin+side(l.ShadowY))
	}
	return sb.String()
}

// barFilter returns the `drawbox` that fills the bar, with its trailing comma, or "" without a bar. On a clear canvas
// the box replaces the pixels, alpha included, as a blended one would leave a translucent bar fully clear. On the
// opaque black canvas it blends, so a translucent bar shows black through it.
func barFilter(tl *project.Timeline, l project.TitleLook, clear bool) string {
	if l.Bar == nil {
		return ""
	}
	bx, by, bw, bh := l.BarRect(tl.Width, tl.Height)
	replace := ""
	if clear {
		replace = ":replace=1"
	}
	return fmt.Sprintf("drawbox=x=%d:y=%d:w=%d:h=%d:color=%s:t=fill%s,", bx, by, bw, bh, drawColor(l.Bar.Color), replace)
}

// barLetters places the letters inside the bar: centred between its top and bottom, and aligned to its left,
// center or right by the horizontal word, with the bar's padding as the gap from the edge.
func barLetters(tl *project.Timeline, l project.TitleLook, x, y, align *string) {
	bx, by, bw, bh := l.BarRect(tl.Width, tl.Height)
	*y = fmt.Sprintf("%d+(%d-text_h)/2", by, bh)
	switch l.Horizontal {
	case "left":
		*x, *align = fmt.Sprint(bx+l.Bar.Padding), "L"
	case "right":
		*x, *align = fmt.Sprintf("%d-text_w", bx+bw-l.Bar.Padding), "R"
	default:
		*x = fmt.Sprintf("%d+(%d-text_w)/2", bx, bw)
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// titleCanvas returns the color of the clear canvas a title is drawn on. drawtext mixes a soft or translucent edge
// with the canvas color even where the canvas is clear, so the canvas takes the color of the outermost layer:
// the box, else the outline, else the shadow, else the letters. Alpha is dropped, as the canvas is clear.
func titleCanvas(l project.TitleLook, letters string) string {
	switch {
	case l.Bar != nil:
		letters = drawColor(l.Bar.Color)
	case l.Box:
		letters = drawColor(l.BoxColor)
	case l.OutlineWidth > 0:
		letters = drawColor(l.OutlineColor)
	case l.ShadowX != 0 || l.ShadowY != 0:
		letters = drawColor(l.ShadowColor)
	}
	return letters[:8]
}
