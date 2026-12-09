package compile

import (
	"fmt"

	"github.com/dalcyhq/dalcy/internal/project"
)

// panFilter writes the clip's pan, if it moves the sound. It is a gain on each side, worked out for every sample from
// the clip's own sample count, so a piece cut from a clip gets the gains of the whole render and a sweep has no steps.
// offset is the piece's first sample inside its clip. aeval puts out double samples, so aformat brings them back.
func panFilter(g *graph, c *project.PlacedClip, offset int64) {
	moved := false
	for _, k := range c.Pan {
		moved = moved || k.Value != 0
	}
	if !moved {
		return
	}
	var left, right string
	if len(c.Pan) == 1 {
		l, r := project.PanGains(c.Pan[0].Value)
		left, right = number(l), number(r)
	} else {
		at := fmt.Sprintf("((n+%d)*%d/%d)", offset, g.tl.FPS, g.tl.AudioRate)
		pan := formula(c.Pan, at)
		left, right = fmt.Sprintf("min(1,1-%s)", pan), fmt.Sprintf("min(1,1+%s)", pan)
	}
	fmt.Fprintf(g, ",aeval=exprs='val(0)*%s|val(1)*%s':c=same,aformat=sample_fmts=fltp", left, right)
}
