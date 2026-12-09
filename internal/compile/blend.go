package compile

import (
	"fmt"

	"github.com/dalcyhq/dalcy/internal/project"
)

// BlendChains returns the filter chains that mix the stream over into the stream under with a blend mode, as one
// stream out. Every render and check builds a blended track through it.
//
// FFmpeg's blend ignores alpha and gives wrong colours on YUV, so the colours are mixed in gbrp. The result goes back to
// 4:2:0 and is laid over the untouched picture below by the alpha of the track, which is how a gap, a fade or an
// opacity decides how much of the blend shows: where the alpha is 0 the picture below is unchanged, bit for bit.
func BlendChains(under, over, out, mode string) []string {
	m, _ := project.FindBlend(mode)
	first, second := out+"_og", out+"_ug"
	if !m.OverFirst {
		first, second = second, first
	}
	return []string{
		fmt.Sprintf("[%s]format=yuv420p,split[%s_u1][%s_u2]", under, out, out),
		fmt.Sprintf("[%s]split[%s_o1][%s_o2]", over, out, out),
		fmt.Sprintf("[%s_o2]alphaextract[%s_m]", out, out),
		fmt.Sprintf("[%s_u1]format=gbrp[%s_ug]", out, out),
		fmt.Sprintf("[%s_o1]format=gbrp[%s_og]", out, out),
		fmt.Sprintf("[%s][%s]blend=all_mode=%s:eof_action=pass,format=yuv420p[%s_b]", first, second, m.Filter, out),
		fmt.Sprintf("[%s_b][%s_m]alphamerge[%s_ba]", out, out, out),
		fmt.Sprintf("[%s_u2][%s_ba]overlay=eof_action=pass:format=auto[%s]", out, out, out),
	}
}

// OpacityAt returns how much of clip c is seen at its frame, from 0 to 1, with its opacity keys and fades.
func OpacityAt(c *project.PlacedClip, frame int) float64 { return opacityAt(c, frame) }
