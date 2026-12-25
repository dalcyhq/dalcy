package project

import "math"

// A speed is written as a decimal with up to 3 places, so it is an exact fraction.
const (
	speedUnit = 1000
	// MinSpeed and MaxSpeed bound a clip's speed.
	MinSpeed = 0.1
	MaxSpeed = 16
	// A ramp must last minRampFrames output frames and have minRampGap frames between its first two keys: on shorter
	// ones the fps filter's choice of frame at the very start no longer follows the slot of each source frame.
	minRampFrames = 4
	minRampGap    = 2
	// MaxRampFrames is the last output frame a speed key may sit on. The graph compares whole numbers of size about
	// L*L*32000 for a piece of L frames, and a double holds whole numbers exactly only up to 2^53 (about 9e15): at
	// 50,000 frames the largest is about 8e13, so every comparison is exact in FFmpeg as it is in Go.
	MaxRampFrames = 50000
)

// Retime is the speed of a clip, constant or keyed, and the number of frames the clip then lasts. A constant speed is
// the fraction P/Q in lowest terms (2 is twice as fast): output frame j of the clip shows source frame floor(j*P/Q)
// of its range, and the clip lasts the fewest frames that reach the end of the range, ceil(F*Q/P) for F source frames.
// A ramp has P and Q zero and Pieces instead; it shows the last source frame that has started by output frame j, and
// lasts as many frames as it takes for source frame F to start.
type Retime struct {
	P, Q   int
	Frames int
	// Source is the number of source frames, F.
	Source int
	Pieces []SpeedPiece
}

// SpeedPiece is a stretch of a speed ramp that starts at output frame T0 and lasts L frames, in which the speed goes
// from A to B thousandths of a source frame per output frame in a straight line. S0 is the source position at T0 and
// End the one at T0+L, both in 1/2000 of a frame, so that they are whole numbers. The last piece goes on for ever with
// A equal to B, and has L 1 only to keep the arithmetic defined.
type SpeedPiece struct {
	T0, L, A, B int
	S0, End     int64
}

// reach is the exact measure of how far into the piece output frame T0+u is: the source position there, in 1/2000 of a
// frame, times L, less the position at T0 times L. A source frame k has started by T0+u when reach(u) is at least
// L*(2000*k - S0).
func (pc SpeedPiece) reach(u int64) int64 {
	l, a, b := int64(pc.L), int64(pc.A), int64(pc.B)
	return 2*l*a*u + (b-a)*u*u
}

// Slot returns the first output frame at which source frame k of a ramp has started. It is found exactly: a closed
// form gives the neighbourhood, and whole-number arithmetic picks the frame. The compiler writes the same steps into the
// graph, so that both agree on every frame.
func (rt *Retime) Slot(k int) int {
	for i, pc := range rt.Pieces {
		if i < len(rt.Pieces)-1 && 2000*int64(k) > pc.End {
			continue
		}
		t := int64(pc.L) * (2000*int64(k) - pc.S0)
		l, a, b := float64(pc.L), float64(pc.A), float64(pc.B)
		u := int64(math.Floor(float64(t) / (l*a + math.Sqrt(l*l*a*a+(b-a)*float64(t)))))
		if pc.reach(u) < t {
			u++
		}
		if pc.reach(u-1) >= t {
			u--
		}
		return pc.T0 + int(max(u, 0))
	}
	return 0
}

// pieceAt returns the piece that output position t, in frames, lies in.
func (rt *Retime) pieceAt(t float64) SpeedPiece {
	pc := rt.Pieces[0]
	for _, next := range rt.Pieces[1:] {
		if t >= float64(next.T0) {
			pc = next
		}
	}
	return pc
}

// SourceAt returns the source position, in frames from the clip's In, after t output frames of a ramp.
func (rt *Retime) SourceAt(t float64) float64 {
	pc := rt.pieceAt(t)
	u := t - float64(pc.T0)
	a, b := float64(pc.A)/speedUnit, float64(pc.B)/speedUnit
	return float64(pc.S0)/2000 + a*u + (b-a)*u*u/(2*float64(pc.L))
}

// PosAt returns the output position, in frames as a fraction, at which source position s is played.
func (rt *Retime) PosAt(s float64) float64 {
	if s <= 0 {
		return s / (float64(rt.Pieces[0].A) / speedUnit)
	}
	pc := rt.Pieces[len(rt.Pieces)-1]
	for _, p := range rt.Pieces {
		if s <= float64(p.End)/2000 {
			pc = p
			break
		}
	}
	d := s - float64(pc.S0)/2000
	a, b, l := float64(pc.A)/speedUnit, float64(pc.B)/speedUnit, float64(pc.L)
	return float64(pc.T0) + 2*d/(a+math.Sqrt(a*a+2*(b-a)*d/l))
}

// SourceFrames returns the source frames [first, last) that output frames [a, b) of the clip show, counted from the
// clip's In.
func (rt *Retime) SourceFrames(a, b int) (first, last int) {
	return rt.sourceFrame(a), rt.sourceFrame(b-1) + 1
}

// sourceFrame is the source frame that output frame j shows.
func (rt *Retime) sourceFrame(j int) int {
	if rt.P > 0 {
		return j * rt.P / rt.Q
	}
	// The last k, below Source, that has started by j.
	lo, hi := 0, rt.Source-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if rt.Slot(mid) <= j {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// Pos returns the output frame, as a fraction, at which source position s (frames from the clip's In) is played.
func (rt *Retime) Pos(s float64) float64 {
	if rt.P > 0 {
		return s * float64(rt.Q) / float64(rt.P)
	}
	return rt.PosAt(s)
}

const speedWant = "a speed from 0.1 to 16 with up to 3 decimal places, such as 0.5 or 2"

// speedInRange reports whether v is a speed that dalcy takes: within the bounds, in whole thousandths.
func speedInRange(v float64) bool {
	return v >= MinSpeed && v <= MaxSpeed && math.Abs(v*speedUnit-math.Round(v*speedUnit)) <= 1e-6
}

// speed reads the `speed` of a media clip whose range has been read: a number, or a list of keys. It sets the clip's
// retime. A speed of 1 is no retime.
func (r *resolver) speed(tl *Timeline, p fieldPath, v any, pc *PlacedClip) bool {
	kind := valueKind{read: number, min: MinSpeed, max: MaxSpeed,
		want: speedWant}
	keys, ok := r.curve(tl, p, v, kind, 1<<30)
	if !ok {
		return false
	}
	for i, k := range keys {
		kp := p
		if _, keyed := v.([]any); keyed {
			kp = p.index(i).child("value")
		}
		if !speedInRange(k.Value) {
			r.d.errorf(CodeInvalid, kp, "write %s", kind.want)
			return false
		}
		if k.Ease != "" && k.Ease != EaseLinear && k.Ease != EaseHold {
			r.d.errorf(CodeKeyframe, p.index(i).child("ease"), "a speed key eases with linear or hold, not %q", k.Ease)
			return false
		}
	}
	frames := pc.Out - pc.In
	if len(keys) == 1 {
		n := int(math.Round(keys[0].Value * speedUnit))
		pc.Retime = constantSpeed(float64(n), frames)
		return true
	}
	if last := keys[len(keys)-1]; last.Frame > MaxRampFrames {
		r.d.errorf(CodeInvalid, p.index(len(keys)-1).child("at"),
			"a speed key may be at most %d output frames from the clip's start; this one is at %d", MaxRampFrames, last.Frame)
		return false
	}
	if gap := keys[1].Frame - keys[0].Frame; gap < minRampGap {
		r.d.errorf(CodeInvalid, p.index(1).child("at"),
			"a speed ramp needs its first two keys at least %d output frames apart; these are %d", minRampGap, gap)
		return false
	}
	pc.Retime = ramp(keys, frames)
	if pc.Retime.Frames < minRampFrames {
		r.d.errorf(CodeInvalid, p, "a speed ramp needs to last at least %d output frames; this one lasts %d",
			minRampFrames, pc.Retime.Frames)
		return false
	}
	return true
}

// constantSpeed is the retime of n/1000 times the speed over the given number of source frames, or nil for 1.
func constantSpeed(n float64, frames int) *Retime {
	num, den := int(n), speedUnit
	for a, b := num, den; ; a, b = b, a%b {
		if b == 0 {
			num, den = num/a, den/a
			break
		}
	}
	if num == den {
		return nil
	}
	return &Retime{P: num, Q: den, Source: frames, Frames: (frames*den + num - 1) / num}
}

// ramp is the retime of a speed that follows the keys, a line from each key's value to the next one's unless the next
// key holds. Before the first key the speed is its value, and after the last it is the last key's.
func ramp(keys Curve, frames int) *Retime {
	rt := &Retime{Source: frames}
	at, s := 0, int64(0)
	thousandths := func(v float64) int { return int(math.Round(v * speedUnit)) }
	add := func(to, a, b int) {
		pc := SpeedPiece{T0: at, L: to - at, A: a, B: b, S0: s}
		pc.End = s + int64(pc.L)*int64(a+b)
		rt.Pieces = append(rt.Pieces, pc)
		at, s = to, pc.End
	}
	if keys[0].Frame > 0 {
		add(keys[0].Frame, thousandths(keys[0].Value), thousandths(keys[0].Value))
	}
	for i := 1; i < len(keys); i++ {
		a, b := thousandths(keys[i-1].Value), thousandths(keys[i].Value)
		if keys[i].Ease == EaseHold {
			b = a
		}
		add(keys[i].Frame, a, b)
	}
	last := thousandths(keys[len(keys)-1].Value)
	rt.Pieces = append(rt.Pieces, SpeedPiece{T0: at, L: 1, A: last, B: last, S0: s})
	rt.Frames = rt.Slot(frames)
	return rt
}
