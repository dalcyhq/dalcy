package compile

import (
	"fmt"
	"slices"
	"strings"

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

// SeekStart is where c's picture input would start: the output frame, counted from the first frame of the source, and
// the -ss value in seconds. The frame is zero and reason says why when the clip decodes from the start.
//
// The picture chains count frames after `setpts=PTS-STARTPTS,fps=F`, which rounds each source timestamp to the
// output grid counted from source frame 0. Starting at source frame n moves that origin, and the grid stays the same
// only when n frames last a whole number of output frames (n/R = frame/F) and the frame's timestamp is exactly n
// frames after the first one. The start is the largest such frame not after the margin before c.In, and -ss is half a
// source frame early so that frame n is the first one read.
//
// A stabilized clip seeks in its second pass only: the analysis decodes the clip's range from the start, once, and is
// kept, so the seek check can run the second pass.
//
// Seeking is allowed for a constant-rate picture whose first frame has timestamp 0, in a container whose seeking has
// been tested against decoding from the start: MP4 and Matroska. The time base must hold a frame's duration in whole
// ticks, because frame times rounded to a coarser base differ by a different amount after a seek, and where two
// frames fall on the edge of an output frame the choice between them changes. The timestamp of frame n itself is
// read from the file before the seek is used.
func SeekStart(tl *project.Timeline, c *project.PlacedClip) (int, float64, string) {
	var v *ffmpeg.VideoStream
	if c.Info != nil {
		v = c.Info.Video
	}
	switch {
	case tl.FullDecode:
		return 0, 0, "--full-decode"
	case !c.Seek:
		return 0, 0, "seek is not set on the clip"
	case c.Kind != project.ClipMedia || v == nil:
		return 0, 0, "not a video file"
	case c.Stabilize != nil && c.Analysis == nil:
		return 0, 0, "the analysis is not made yet"
	case !strings.Contains(c.Info.Format, "mov") && !strings.Contains(c.Info.Format, "matroska"):
		return 0, 0, "seeking is not tested for this container"
	case !v.ConstantRate || v.RateNum <= 0 || v.RateDen <= 0:
		return 0, 0, "the frame rate is not constant"
	case !v.FirstPTSKnown || v.FirstPTS != 0:
		return 0, 0, "the first frame does not have timestamp 0"
	case v.TickNum <= 0 || v.TickDen <= 0 || int64(v.TickDen)*int64(v.RateDen)%(int64(v.RateNum)*v.TickNum) != 0:
		return 0, 0, "the time base does not hold the frame times exactly"
	}
	rate := int64(v.RateDen) * int64(tl.FPS)
	step := int(rate / gcd(int64(v.RateNum), rate))
	frame := (c.In - seekMarginSeconds*tl.FPS) / step * step
	if frame < seekMinSeconds*tl.FPS {
		return 0, 0, fmt.Sprintf("the clip starts less than %d s into the source", seekMinSeconds+seekMarginSeconds)
	}
	// -ss counts from the start of the file, the first picture from its own start time.
	ss := v.StartTime - c.Info.StartTime + float64(frame)/float64(tl.FPS) - 0.5*float64(v.RateDen)/float64(v.RateNum)
	return frame, ss, ""
}

// SourceFrameTicks is the time base ticks from the first source frame to the one at which output frame `frame`, a
// SeekStart result, starts. The file's timestamp there must be the first frame's plus this.
func SourceFrameTicks(tl *project.Timeline, v *ffmpeg.VideoStream, frame int) int64 {
	n := int64(frame) * int64(v.RateNum) / (int64(v.RateDen) * int64(tl.FPS))
	return n * int64(v.TickDen) * int64(v.RateDen) / (int64(v.RateNum) * v.TickNum)
}

// seekPoint returns the seek chosen for c, or nil and the reason the picture decodes from the start.
func seekPoint(tl *project.Timeline, c *project.PlacedClip) (*seek, string) {
	frame, ss, reason := SeekStart(tl, c)
	if reason == "" && !c.SeekOK {
		reason = c.SeekRefusal
		if reason == "" {
			reason = "the seek was not checked"
		}
	}
	if reason != "" {
		return nil, reason
	}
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

// SeekCheckArgs returns the ffmpeg arguments, run in the project directory, that print the hashes of five frames of
// the clip: its first, quarter, middle, three-quarter and last frame, as the clip's own filters make them. The input is
// opened at the seek point, or from the start when seeked is false. SeekStart must have chosen a seek for c. The two
// outputs are equal when the seek keeps the clip's frames.
func SeekCheckArgs(tl *project.Timeline, c *project.PlacedClip, seeked bool) []string {
	g := &graph{tl: tl, force: forceFull}
	if seeked {
		g.force = forceSeek
	}
	g.videoPiece(piece{clip: c, from: c.Start, to: c.End()}, true, "v")
	length := c.End() - c.Start
	var pick []string
	for _, n := range []int{0, length / 4, length / 2, 3 * length / 4, length - 1} {
		if e := fmt.Sprintf("eq(n,%d)", n); !slices.Contains(pick, e) {
			pick = append(pick, e)
		}
	}
	g.chain("[v]select='%s',setpts=N[o]", strings.Join(pick, "+"))
	args := append([]string{"-v", "error"}, g.inputArgs()...)
	return append(args, "-filter_complex", g.String(), "-map", "[o]", "-fps_mode", "passthrough", "-f", "framemd5", "-")
}
