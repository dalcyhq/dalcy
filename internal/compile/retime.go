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

// tempoTail is the samples of silence that follow the source range into atempo, which keeps back the last stretch of
// its input until more arrives and otherwise drops it.
const tempoTail = 8192

// retimeSound plays exactly the source samples [from, to) at the clip's speed and gives total samples, padded with
// silence at the end where the tempo change leaves it short. Only silence, never source sound from outside the range,
// follows the range into atempo.
func retimeSound(ratio float64, from, to, total int64) string {
	return fmt.Sprintf("apad=whole_len=%d,atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS,apad=pad_len=%d,%s,"+
		"apad=whole_len=%d,atrim=end_sample=%d,asetpts=PTS-STARTPTS", to, from, to, tempoTail, tempo(ratio), total, total)
}

// tempo returns the atempo filters that play sound at the given speed, in steps of at most 2 and at least 0.5.
func tempo(ratio float64) string {
	var steps []string
	for ; ratio > 2; ratio /= 2 {
		steps = append(steps, "atempo=2")
	}
	for ; ratio < 0.5; ratio *= 2 {
		steps = append(steps, "atempo=0.5")
	}
	steps = append(steps, fmt.Sprintf("atempo=%.9g", ratio))
	return strings.Join(steps, ",")
}
