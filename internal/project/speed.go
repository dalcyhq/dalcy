package project

import "math"

// A speed is written as a decimal with up to 3 places, so it is an exact fraction.
const (
	speedUnit = 1000
	// MinSpeed and MaxSpeed bound a clip's speed.
	MinSpeed = 0.1
	MaxSpeed = 16
)

// Retime is the constant speed of a clip, the fraction P/Q in lowest terms (2 is twice as fast), and the number of
// frames the clip then lasts. Output frame j of the clip shows source frame floor(j*P/Q) of its range, and the clip
// lasts the least number of frames that reaches the end of the range: ceil(F*Q/P) for F source frames.
type Retime struct {
	P, Q   int
	Frames int
}

// SourceFrame returns the source frame, counted from the clip's In, that output frame j of the clip shows.
func (rt *Retime) SourceFrame(j int) int { return j * rt.P / rt.Q }

// SourceFrames returns the source frames [first, last) that output frames [a, b) of the clip show, counted from the
// clip's In.
func (rt *Retime) SourceFrames(a, b int) (first, last int) {
	return rt.SourceFrame(a), rt.SourceFrame(b-1) + 1
}

// Slot returns the first output frame of the clip that shows source frame k or a later one, which is where frame k
// starts to be on screen: ceil(k*Q/P).
func (rt *Retime) Slot(k int) int { return (k*rt.Q + rt.P - 1) / rt.P }

// minTempoSamples is the fewest samples atempo may be asked to produce: measured with FFmpeg 9.1, a stretch that comes
// out shorter (6,000 samples at 8x, 12,000 at 16x) fails the render with "Invalid data" once other sound follows.
const minTempoSamples = 1024

// speed reads the `speed` of a media clip whose range has been read, and sets its retime. A speed of 1 is no retime.
func (r *resolver) speed(tl *Timeline, p fieldPath, v any, pc *PlacedClip) bool {
	f, ok := number(v)
	n := math.Round(f * speedUnit)
	if !ok || math.Abs(f*speedUnit-n) > 1e-6 || n < MinSpeed*speedUnit || n > MaxSpeed*speedUnit {
		r.d.errorf(CodeInvalid, p, "write a speed from %g to %d with up to 3 decimal places, such as 0.5 or 2", MinSpeed, MaxSpeed)
		return false
	}
	num, den := int(n), speedUnit
	for a, b := num, den; ; a, b = b, a%b {
		if b == 0 {
			num, den = num/a, den/a
			break
		}
	}
	if num == den {
		return true
	}
	frames := pc.Out - pc.In
	// The sound of the range, played faster, must still have minTempoSamples samples.
	if need := (minTempoSamples*num*tl.FPS + den*tl.AudioRate - 1) / (den * tl.AudioRate); pc.Audio && num > den && frames < need {
		r.d.errorf(CodeInvalid, p, "a clip with sound at this speed needs at least %d source frames (in to out) at %d fps; this one has %d",
			need, tl.FPS, frames)
		return false
	}
	pc.Retime = &Retime{P: num, Q: den, Frames: (frames*den + num - 1) / num}
	return true
}
