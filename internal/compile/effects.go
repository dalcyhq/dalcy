package compile

import (
	"fmt"
	"math"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// formula writes a curve as an ffmpeg expression of the clip frame given by the expression at. It computes what
// Curve.At does.
func formula(c project.Curve, at string) string {
	last := c[len(c)-1]
	expr := number(last.Value)
	for i := len(c) - 1; i > 0; i-- {
		a, b := c[i-1], c[i]
		u := fmt.Sprintf("((%s-%d)/%d)", at, a.Frame, b.Frame-a.Frame)
		switch b.Ease {
		case project.EaseIn:
			u = fmt.Sprintf("pow(%s,2)", u)
		case project.EaseOut:
			u = fmt.Sprintf("(1-pow(1-%s,2))", u)
		case project.EaseInOut:
			u = fmt.Sprintf("if(lt(%s,0.5),2*pow(%s,2),1-2*pow(1-%s,2))", u, u, u)
		case project.EaseHold:
			u = "0"
		}
		expr = fmt.Sprintf("if(lt(%s,%d),%s+%s*%s,%s)", at, b.Frame, number(a.Value), number(b.Value-a.Value), u, expr)
	}
	if len(c) == 1 {
		return expr
	}
	return fmt.Sprintf("if(lt(%s,%d),%s,%s)", at, c[0].Frame, number(c[0].Value), expr)
}

// number writes a value so that it can follow an operator.
func number(v float64) string {
	if v < 0 {
		return fmt.Sprintf("(%g)", v)
	}
	return fmt.Sprintf("%g", v)
}

func changesPicture(c *project.PlacedClip) bool {
	return c.Transformed() || len(c.Opacity) > 0 || c.FadeIn > 0 || c.FadeOut > 0
}

// opacityAt returns how much of the clip is seen at a clip frame, with its fades. A fade in starts, and a fade out
// ends, on a frame that is not seen at all.
func opacityAt(c *project.PlacedClip, frame int) float64 {
	v := 1.0
	if len(c.Opacity) > 0 {
		v = c.Opacity.At(float64(frame))
	}
	if c.FadeIn > 0 {
		v *= min(1, float64(frame)/float64(c.FadeIn))
	}
	if c.FadeOut > 0 {
		v *= min(1, float64(c.Length()-1-frame)/float64(c.FadeOut))
	}
	return v
}

// effectPiece builds the piece on transparency, applies its effects and lays it on a canvas of the output size:
// black on the first track, transparent above.
func (g *graph) effectPiece(p piece, base bool, label string) {
	tl, c := g.tl, p.clip
	frames, first := p.to-p.from, p.from-c.Start
	g.plainPiece(p, false, label+"_in")
	var chain strings.Builder
	g.alpha(&chain, c, label, first, frames)

	// t is the time from the piece's first frame, in every filter below.
	at := fmt.Sprintf("(round(t*%d)+%d)", tl.FPS, first)
	width, height := tl.Width, tl.Height
	if len(c.Rotate) > 0 {
		// A square as wide as the picture's diagonal holds it at any angle.
		side := int(math.Ceil(math.Hypot(float64(width), float64(height))/2)) * 2
		width, height = side, side
		fmt.Fprintf(&chain, "rotate=a='(%s)*PI/180':ow=%d:oh=%d:c=none,", formula(c.Rotate, at), side, side)
	}
	w, h := fmt.Sprint(width), fmt.Sprint(height)
	if len(c.Scale) > 0 {
		s := formula(c.Scale, at)
		w = fmt.Sprintf("max(2,2*trunc(%d*(%s)/2))", width, s)
		h = fmt.Sprintf("max(2,2*trunc(%d*(%s)/2))", height, s)
		fmt.Fprintf(&chain, "scale=w='%s':h='%s':eval=frame,", w, h)
	}
	g.chain("[%s_in]%sformat=yuva444p[%s_fx]", label, chain.String(), label)

	x, y := "0", "0"
	if len(c.X) > 0 {
		x = formula(c.X, at)
	}
	if len(c.Y) > 0 {
		y = formula(c.Y, at)
	}
	// The picture is placed on full-resolution colour: on a 4:2:0 canvas it could only move by two pixels.
	color, canvas, format := "black", "yuv444p", "yuv420p"
	if !base {
		color, canvas, format = "black@0", "yuva444p", "yuva420p"
	}
	g.chain("color=c=%s:s=%dx%d:r=%d,format=%s,trim=end_frame=%d,setpts=PTS-STARTPTS[%s_bg]",
		color, tl.Width, tl.Height, tl.FPS, canvas, frames, label)
	// The picture is centred by its size as computed above: overlay does not follow a size that changes.
	g.chain("[%s_bg][%s_fx]overlay=x='(%d-(%s))/2+(%s)':y='(%d-(%s))/2+(%s)':eval=frame:eof_action=pass:format=yuv444,"+
		"setsar=1,format=%s[%s]", label, label, tl.Width, w, x, tl.Height, h, y, format, label)
}

// alpha appends the filters that set how much of the clip is seen.
func (g *graph) alpha(chain *strings.Builder, c *project.PlacedClip, label string, first, frames int) {
	if len(c.Opacity) == 0 && c.FadeIn == 0 && c.FadeOut == 0 {
		return
	}
	chain.WriteString("format=rgba,")
	g.sent(chain, "colorchannelmixer@"+label, "aa", frames, func(n int) float64 { return opacityAt(c, first+n) })
}

// sent appends a filter, named so that commands reach only it, whose option takes a number and not an expression: a
// changing value is sent to it frame by frame.
func (g *graph) sent(chain *strings.Builder, filter, option string, frames int, value func(int) float64) {
	g.sentAll(chain, filter, []string{option}, frames, value)
}

// sentAll is sent for several options that always hold the same value, such as the two sigmas of gblur.
func (g *graph) sentAll(chain *strings.Builder, filter string, options []string, frames int, value func(int) float64) {
	start := value(0)
	var commands []string
	previous := start
	for n := 1; n < frames; n++ {
		if v := value(n); v != previous {
			// The command is due before its frame arrives.
			set := make([]string, len(options))
			for i, o := range options {
				set[i] = fmt.Sprintf("%s %s %.4f", filter, o, v)
			}
			commands = append(commands, fmt.Sprintf("%.6f %s", (float64(n)-0.5)/float64(g.tl.FPS), strings.Join(set, ",")))
			previous = v
		}
	}
	if len(commands) > 0 {
		fmt.Fprintf(chain, "sendcmd=c='%s',", strings.Join(commands, ";"))
	}
	start1 := make([]string, len(options))
	for i, o := range options {
		start1[i] = fmt.Sprintf("%s=%.4f", o, start)
	}
	fmt.Fprintf(chain, "%s=%s,", filter, strings.Join(start1, ":"))
}
