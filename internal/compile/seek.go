package compile

import (
	"fmt"
	"math"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// A clip that starts at least seekMinSeconds into its file opens the picture near that point, seekMarginSeconds
// before the first frame it shows, instead of decoding from the start.
const (
	seekMinSeconds    = 10
	seekMarginSeconds = 2
)

// seek is where a clip's picture input starts.
type seek struct {
	// frame is the output frame, counted from the first frame of the source, at which the input starts. Every frame
	// number in the clip's picture chains is reduced by it.
	frame int
	// ss is the -ss value, in seconds from the start of the file.
	ss float64
}

// seekPoint decides where c's picture input starts. A nil seek means the input is decoded from its first frame, and
// reason says why. The result depends only on the clip, the output rate and the options.
//
// The picture chains count frames after `setpts=PTS-STARTPTS,fps=F`, which rounds each source timestamp to the
// output grid counted from source frame 0. Starting at source frame n moves that origin, and the grid stays the same
// only when n frames last a whole number of output frames: n/R = frame/F. The start is therefore the largest such
// frame not after the margin before c.In, and -ss is half a source frame early so that frame n is the first one read.
func seekPoint(tl *project.Timeline, c *project.PlacedClip) (*seek, string) {
	var v *ffmpeg.VideoStream
	if c.Info != nil {
		v = c.Info.Video
	}
	switch {
	case tl.FullDecode:
		return nil, "--full-decode"
	case c.Kind != project.ClipMedia || v == nil:
		return nil, "not a video file"
	case c.Stabilize != nil:
		return nil, "stabilized"
	case !v.ConstantRate || v.RateNum <= 0 || v.RateDen <= 0:
		return nil, "the frame rate is not constant"
	case v.TickNum <= 0 || v.TickDen <= 0 || int64(v.TickDen)*int64(v.RateDen)%(int64(v.RateNum)*v.TickNum) != 0:
		// A frame time rounded to the time base differs from the next frame's by a different amount after a seek,
		// and where two frames' times fall on the edge of an output frame the choice between them changes.
		return nil, "the time base does not hold the frame times exactly"
	case v.Frames > 0 && v.Duration > 0 && math.Abs(v.Seconds()-v.Duration) > 2*float64(v.RateDen)/float64(v.RateNum):
		return nil, "the frame count does not match the length"
	}
	rate := int64(v.RateDen) * int64(tl.FPS)
	step := int(rate / gcd(int64(v.RateNum), rate))
	frame := (c.In - seekMarginSeconds*tl.FPS) / step * step
	if frame < seekMinSeconds*tl.FPS {
		return nil, fmt.Sprintf("the clip starts less than %d s into the source", seekMinSeconds+seekMarginSeconds)
	}
	// -ss counts from the start of the file, the first picture from its own start time.
	ss := v.StartTime - c.Info.StartTime + float64(frame)/float64(tl.FPS) - 0.5*float64(v.RateDen)/float64(v.RateNum)
	return &seek{frame: frame, ss: ss}, ""
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// seekNote is the line that graph prints for a clip's picture input.
func seekNote(c *project.PlacedClip, s *seek, reason string, fps int) string {
	if s == nil {
		return fmt.Sprintf("clip %s: full decode (%s)", c.Name(), reason)
	}
	return fmt.Sprintf("clip %s: seek to frame %d (%.3f s)", c.Name(), s.frame, float64(s.frame)/float64(fps))
}
