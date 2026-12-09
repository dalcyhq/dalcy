package compile

import (
	"fmt"
	"math"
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

// tempoContext is the source samples that atempo gets on each side of what it is asked for. On a short input its
// windowed overlap-add makes few or no samples (a one-frame clip at 4x gave none), so the clip's own samples are
// taken from the middle of a longer stretch.
const tempoContext = 4096

// retimeSound plays source samples [from, to) at the clip's speed and gives exactly total samples. The stretch is
// widened by tempoContext on each side, passed through atempo, and the widened part is cut off again.
func retimeSound(rt *project.Retime, from, to, total int64) string {
	lo := max(0, from-tempoContext)
	ratio := float64(rt.P) / float64(rt.Q)
	head := int64(math.Round(float64(from-lo) / ratio))
	return fmt.Sprintf("apad=whole_len=%d,atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS,%s,"+
		"atrim=start_sample=%d,asetpts=PTS-STARTPTS,apad=whole_len=%d,atrim=end_sample=%d,asetpts=PTS-STARTPTS",
		to+tempoContext, lo, to+tempoContext, tempo(ratio), head, total, total)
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
