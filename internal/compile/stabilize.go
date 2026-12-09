package compile

import (
	"fmt"

	"github.com/dalcyhq/dalcy/internal/project"
)

// The fixed options of the two vidstab passes. Shakiness 5 and accuracy 15 are vidstab's defaults for a handheld
// shot; crop=keep leaves the edge a moved picture uncovers as the previous frame's, not black.
const (
	stabShakiness = 5
	stabAccuracy  = 15
)

// StabilizeKey is the text that the analysis of a clip depends on besides the bytes of its media: the frames
// analyzed, the size they are scaled to and the detection options. The first pass has none of the effect's own
// options, so changing `smoothing` or `zoom` reuses the analysis.
func StabilizeKey(tl *project.Timeline, c *project.PlacedClip) string {
	return fmt.Sprintf("stabilize-v1 in=%d out=%d fps=%d size=%dx%d shakiness=%d accuracy=%d",
		c.In, c.Out, tl.FPS, tl.Width, tl.Height, stabShakiness, stabAccuracy)
}

// stabSource gives the filters that make the clip's whole picture range, at the size it is fitted to and before any
// bars: both passes see these frames, so the transforms found by the first line up with the frames of the second.
// skip is the frames before the start of the input, which a seek leaves out; the first pass has none.
func stabSource(tl *project.Timeline, c *project.PlacedClip, skip int) string {
	return fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d,trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,"+
		"scale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2:reset_sar=1,format=yuv420p",
		tl.FPS, c.In-skip, c.Out-skip, tl.Width, tl.Height)
}

// Analysis plans the first pass of stabilizing c: its picture through vidstabdetect, to nowhere, writing the motion
// file result (relative to the project directory, and made of characters a filter option takes as they are).
func Analysis(tl *project.Timeline, c *project.PlacedClip, graphFile, result string) *Plan {
	g := &graph{tl: tl}
	g.chain("[%d:v:0]%s,vidstabdetect=shakiness=%d:accuracy=%d:result=%s[stab]",
		g.input(c), stabSource(tl, c, 0), stabShakiness, stabAccuracy, result)
	args := append(g.inputArgs(), "-/filter_complex", graphFile, "-map", "[stab]", "-f", "null", "-")
	return &Plan{Graph: g.String(), Args: args}
}

// stabilize returns the filters of the second pass for the part of the clip that starts first frames in: they run
// over the whole clip and then keep the frames of the piece.
func stabilize(tl *project.Timeline, c *project.PlacedClip, first, frames int) string {
	s := c.Stabilize
	zoom := fmt.Sprintf("optzoom=0:zoom=%g", s.Zoom)
	if s.AutoZoom {
		zoom = "optzoom=1"
	}
	return fmt.Sprintf("vidstabtransform=input=%s:smoothing=%d:%s:crop=keep:interpol=bicubic,"+
		"trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS", c.Analysis.File, s.Smoothing, zoom, first, first+frames)
}
