package compile

import (
	"fmt"
	"math"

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

// retimeSound plays exactly the source samples [from, to) at the speed ratio, like tape: the samples are read as if
// the rate were ratio times the output rate and resampled to it, so the pitch follows the speed and the length is the
// span divided by the speed. The result is padded or cut to exactly total samples. Nothing outside the range is read.
func retimeSound(rate int, ratio float64, from, to, total int64) string {
	return fmt.Sprintf("apad=whole_len=%d,atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS,asetrate=%d,aresample=%d,"+
		"apad=whole_len=%d,atrim=end_sample=%d,asetpts=PTS-STARTPTS", to, from, to, int(math.Round(float64(rate)*ratio)), rate, total, total)
}
