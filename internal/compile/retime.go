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

// resamplePad is the samples of silence that follow the source range into the resampler, which otherwise keeps back the
// last stretch of a short input and gives no sound at all for a few samples.
const resamplePad = 4096

// retimeSound plays exactly the source samples [from, to) at the speed ratio, like tape: the samples are read as if
// the rate were ratio times the output rate and resampled to it, so the pitch follows the speed and the length is the
// span divided by the speed. Silence, never other source sound, follows the span into the resampler and is cut off
// again at the span's length; the result is padded or cut to exactly total samples.
func retimeSound(rate int, ratio float64, from, to, total int64) string {
	span := int64(math.Round(float64(to-from) / ratio))
	return fmt.Sprintf("apad=whole_len=%d,atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS,apad=pad_len=%d,"+
		"asetrate=%d,aresample=%d,atrim=end_sample=%d,apad=whole_len=%d,atrim=end_sample=%d,asetpts=PTS-STARTPTS",
		to, from, to, resamplePad, int(math.Round(float64(rate)*ratio)), rate, span, total, total)
}
