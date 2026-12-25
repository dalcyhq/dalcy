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
// at slot ceil(k*Q/P), or the slot of a speed ramp's closed form; the first frame of the piece may have started before a, so its slot is held at 0, and tpad
// repeats the last frame to the end of the piece. skip is the frames before the start of the input, which a seek
// leaves out of the source.
func retimeHead(c *project.PlacedClip, a, b, fps, skip int) string {
	return retimeFrames(c.Retime, frameGrid(fps), c.In-skip, a, b, fps)
}

// frameGrid puts a video's frames on the program's frame grid, from its first frame at time 0.
func frameGrid(fps int) string { return fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d,", fps) }

// retimeFrames is the chain of retimeHead for a video that grid puts on the program's frame grid, and whose frame in is
// the first one that rt plays.
func retimeFrames(rt *project.Retime, grid string, in, a, b, fps int) string {
	first, last := rt.SourceFrames(a, b)
	return grid + fmt.Sprintf("trim=start_frame=%d:end_frame=%d,"+
		"setpts='max(0,%s-%d)',fps=%d:round=down,tpad=stop_mode=clone:stop=-1,"+
		"trim=end_frame=%d,setpts=PTS-STARTPTS,",
		in+first, in+last, slotExpr(rt, fmt.Sprintf("(N+%d)", first)), a, fps, b-a)
}

// slotExpr is the first output frame that shows source frame k, written for setpts. A ramp's is nested by piece with
// the steps of project.Retime.Slot: a closed form gives the neighbourhood, and the sums below, which are whole numbers
// that a double holds exactly, pick the frame, so that Go and FFmpeg find the same frame for every source frame.
func slotExpr(rt *project.Retime, k string) string {
	if rt.P > 0 {
		return fmt.Sprintf("ceil(%s*%d/%d)", k, rt.Q, rt.P)
	}
	var expr string
	for i := len(rt.Pieces) - 1; i >= 0; i-- {
		pc := rt.Pieces[i]
		reach := func(u string) string {
			return fmt.Sprintf("(2*%d*%d*%s+(%d-%d)*%s*%s)", pc.L, pc.A, u, pc.B, pc.A, u, u)
		}
		// The two corrections are applied in order, the second to the result of the first, as project.Retime.Slot does.
		piece := fmt.Sprintf("%d+st(1,st(1,floor(st(0,%d*(2000*%s-%d))/(%d*%d+sqrt(%d*%d*%d*%d+(%d-%d)*ld(0)))))"+
			"+lt(%s,ld(0)))-gte(%s,ld(0))",
			pc.T0, pc.L, k, pc.S0, pc.L, pc.A, pc.L, pc.L, pc.A, pc.A, pc.B, pc.A,
			reach("ld(1)"), reach("(ld(1)-1)"))
		if expr == "" {
			expr = piece
		} else {
			expr = fmt.Sprintf("if(lte(2000*%s,%d),%s,%s)", k, pc.End, piece, expr)
		}
	}
	return "(" + expr + ")"
}

// rampGroup is the output frames that share one resampling ratio in the sound of a speed ramp.
const rampGroup = 6

// rampSound ends the chain that holds the clip's source sound with a split, and builds the clip's sound at the speed
// of its ramp from groups of rampGroup output frames. A group takes the source samples its frames cover, at the
// constant ratio that fits them, and gives exactly its samples; the groups are joined on the pad label_r, and a new
// chain is begun on it for the caller to go on with.
func (g *graph) rampSound(c *project.PlacedClip, label string, base int64) {
	at := func(frame int) int64 { return SampleAt(frame, g.tl.FPS, g.tl.AudioRate) }
	rt := c.Retime
	groups := (rt.Frames + rampGroup - 1) / rampGroup
	var outs, joined strings.Builder
	for n := range groups {
		fmt.Fprintf(&outs, "[%s_s%d]", label, n)
		fmt.Fprintf(&joined, "[%s_g%d]", label, n)
	}
	fmt.Fprintf(g, "apad=whole_len=%d,asplit=%d%s", at(c.Out), groups, outs.String())
	source := func(frame int) int64 {
		s := base + int64(math.Round(rt.SourceAt(float64(frame))*float64(g.tl.AudioRate)/float64(g.tl.FPS)))
		return min(s, at(c.Out))
	}
	for n := range groups {
		a, b := n*rampGroup, min(rt.Frames, (n+1)*rampGroup)
		from, to := source(a), source(b)
		to = max(to, from+1)
		total := at(c.Start+b) - at(c.Start+a)
		// The span is played for as long as its source takes at the ramp's speed. The last group's frames run past
		// the end of the range, so it plays for less than its frames and the rest is silence.
		played := total
		if b == rt.Frames {
			played = min(total, max(1, int64(math.Round((rt.PosAt(float64(rt.Source))-float64(a))*
				float64(g.tl.AudioRate)/float64(g.tl.FPS)))))
		}
		g.chain("[%s_s%d]%s[%s_g%d]", label, n, retimeSound(g.tl.AudioRate, float64(to-from)/float64(played), from, to, total), label, n)
	}
	g.chain("%sconcat=n=%d:v=0:a=1[%s_r]", joined.String(), groups, label)
	g.chain("[%s_r]", label)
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
