package compile

import (
	"strings"
)

// textPiece draws a text clip's letters in the middle of the picture: on black on the first track, and on nothing
// above it.
func (g *graph) textPiece(p piece, base bool, label string) {
	tl, c := g.tl, p.clip
	letters := "0x" + strings.TrimPrefix(c.Color, "#")
	// The clear canvas has the letters' color, so their soft edges do not fade towards another one.
	canvas, format := letters+"@0", "yuva420p"
	// A grade must color only the letters, so graded text on the first track is drawn on nothing and then put on black.
	flatten := ""
	if base {
		format = "yuv420p"
		if len(c.Grades) == 0 {
			canvas = "black"
		} else {
			flatten = "format=rgba,premultiply=inplace=1,"
		}
	}
	// `fontfile` also takes a fontconfig name with a style; `font` takes only a family.
	g.chain("color=c=%s:s=%dx%d:r=%d,format=rgba,trim=end_frame=%d,setpts=PTS-STARTPTS,setsar=1,"+
		"drawtext=fontfile=%s:fontsize=%d:fontcolor=%s:expansion=none:text=%s:text_align=C:x=(w-text_w)/2:y=(h-text_h)/2[%s_t]",
		canvas, tl.Width, tl.Height, tl.FPS, p.to-p.from, escape(c.Font), c.Size, letters, escape(c.Text), label)
	from := label + "_t"
	if len(c.Grades) > 0 {
		from = g.grade(c, from, label, p.from-c.Start, p.to-p.from, true, 1)
	}
	g.chain("[%s]%sformat=%s[%s]", from, flatten, format, label)
}
