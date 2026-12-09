package compile

import (
	"fmt"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// SmoothOptions is the interpolator's option table: motion-compensated interpolation with adaptive overlapped blocks,
// bidirectional motion search and variable block sizes, and scene detection by frame difference. Where the detector
// finds a cut between two source frames, the frames made between them repeat the first, so shots are not blended. A
// source frame that falls on an output frame comes out as it is.
var SmoothOptions = []string{"mi_mode=mci", "mc_mode=aobmc", "me_mode=bidir", "vsbmc=1", "scd=fdiff", "scd_threshold=10"}

const (
	// smoothMargin is the source frames kept on each side of the ones a piece shows, so the interpolator sees both
	// neighbours of every frame it makes.
	smoothMargin = 1
	// smoothPad is the copies of the last source frame that follow the piece's source frames, so that frames after
	// the last source frame, which the retimed clip holds, are made as that frame.
	smoothPad = 2
)

// smoothSpan gives the source frames [f0, f1) that output frames [a, b) of a smooth clip are made from, and j0, the
// output frame that source frame f0 lands on. f0 is a multiple of the speed's numerator P, so j0 = f0*Q/P is a whole
// frame and the interpolator's output grid sits on the clip's own frames, whichever frame the piece starts at: a
// piece that starts inside the clip makes the same frames as the whole clip does. Output frame j shows the source at
// j*P/Q, the position floor(j*P/Q) of Retime. rt must be a constant speed.
func smoothSpan(rt *project.Retime, a, b int) (f0, f1, j0 int) {
	lo := max(a*rt.P/rt.Q-smoothMargin, 0)
	f0 = lo - lo%rt.P
	hi := ((b-1)*rt.P+rt.Q-1)/rt.Q + smoothMargin
	f1 = min(hi+1, rt.Source)
	return f0, f1, f0 / rt.P * rt.Q
}

// SmoothHead is the filter text, ending in a comma, that takes the source frames of output frames [a, b) of the
// smooth clip c, puts them on the stretched time line of its speed, and leaves them for the scale. SmoothTail makes
// the output frames from them. Render and checks use these two, and nothing else decides how a clip is smoothed.
// skip is the frames before the start of the input, which a seek leaves out of the source.
func SmoothHead(c *project.PlacedClip, a, b, fps, skip int) string {
	rt := c.Retime
	f0, f1, _ := smoothSpan(rt, a, b)
	return fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d,trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,"+
		"tpad=stop_mode=clone:stop=%d,settb=1/%d,setpts=PTS*%d/%d,",
		fps, c.In-skip+f0, c.In-skip+f1, smoothPad, fps*rt.P, rt.Q, rt.P)
}

// SmoothFilter is the interpolator at the output rate fps.
func SmoothFilter(fps int) string {
	return fmt.Sprintf("minterpolate=fps=%d:%s", fps, strings.Join(SmoothOptions, ":"))
}

// SmoothTail is the filter text, without a comma at its end, that interpolates the frames SmoothHead left to the
// output rate and keeps output frames [a, b) of the clip.
func SmoothTail(c *project.PlacedClip, a, b, fps int) string {
	_, _, j0 := smoothSpan(c.Retime, a, b)
	return fmt.Sprintf("%s,trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS", SmoothFilter(fps), a-j0, b-j0)
}
