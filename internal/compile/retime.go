package compile

import (
	"fmt"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// retimeHead takes the source frames that output frames [a, b) of a retimed clip show, and gives each its place on the
// output frame grid. fps keeps the last frame that lands in a slot and repeats the last frame into slots with none,
// so slot j shows the latest source frame that has started by j, which is source frame floor(j*P/Q). Frame k starts
// at slot ceil(k*Q/P); the first frame of the piece may have started before a, so its slot is held at 0, and tpad
// repeats the last frame to the end of the piece.
func retimeHead(c *project.PlacedClip, a, b, fps int) string {
	rt := c.Retime
	first, last := rt.SourceFrames(a, b)
	return fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d,trim=start_frame=%d:end_frame=%d,"+
		"setpts='max(0,ceil((N+%d)*%d/%d)-%d)',fps=%d:round=down,tpad=stop_mode=clone:stop=-1,"+
		"trim=end_frame=%d,setpts=PTS-STARTPTS,",
		fps, c.In+first, c.In+last, first, rt.Q, rt.P, a, fps, b-a)
}

// tempo returns the atempo filters that play sound at the speed P/Q. One atempo takes factors from 0.5 up, so a
// slower speed is made of steps of 0.5 and the rest.
func tempo(rt *project.Retime) string {
	var steps []string
	r := float64(rt.P) / float64(rt.Q)
	for ; r < 0.5; r *= 2 {
		steps = append(steps, "atempo=0.5")
	}
	steps = append(steps, fmt.Sprintf("atempo=%.9g", r))
	return strings.Join(steps, ",")
}
