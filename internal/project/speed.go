package project

import "math"

// A speed is written as a decimal with up to 3 places, so it is an exact fraction.
const (
	speedUnit = 1000
	// MinSpeed and MaxSpeed bound a clip's speed.
	MinSpeed = 0.1
	MaxSpeed = 16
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
// from A to B source frames per output frame in a straight line. S0 is the source position at T0 and End the one at
// T0+L. The last piece goes on for ever with A equal to B, and has L 1 only to keep the arithmetic defined.
type SpeedPiece struct{ T0, L, A, B, S0, End float64 }

// Slot returns the output frame, as a fraction, at which source frame k of a ramp starts. The compiler writes the
// same operations in the same order into the graph, so that both agree on every frame. A source position inside a
// piece is S = A*u + (B-A)*u*u/(2*L) after u frames of it, and u is its root in the form that stays exact when A
// equals B.
func (rt *Retime) Slot(k float64) float64 {
	for i, pc := range rt.Pieces {
		if k <= pc.End || i == len(rt.Pieces)-1 {
			d := k - pc.S0
			return pc.T0 + float64(2*d)/(pc.A+math.Sqrt(float64(pc.A*pc.A)+float64(float64(2*(pc.B-pc.A))*d)/pc.L))
		}
	}
	return 0
}

// SourceAt returns the source position, in frames from the clip's In, after t output frames of a ramp.
func (rt *Retime) SourceAt(t float64) float64 {
	pc := rt.Pieces[0]
	for _, next := range rt.Pieces[1:] {
		if t >= next.T0 {
			pc = next
		}
	}
	u := t - pc.T0
	return pc.S0 + pc.A*u + (pc.B-pc.A)*u*u/(2*pc.L)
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
		if math.Ceil(rt.Slot(float64(mid))) <= float64(j) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// Pos returns the output frame, as a fraction, at which source position s (frames from the clip's In) is played.
func (rt *Retime) Pos(s float64) float64 {
	switch {
	case rt.P > 0:
		return s * float64(rt.Q) / float64(rt.P)
	case s < 0:
		return s / rt.Pieces[0].A
	}
	return rt.Slot(s)
}

// speed reads the `speed` of a media clip whose range has been read: a number, or a list of keys. It sets the clip's
// retime. A speed of 1 is no retime.
func (r *resolver) speed(tl *Timeline, p fieldPath, v any, pc *PlacedClip) bool {
	kind := valueKind{read: number, min: MinSpeed, max: MaxSpeed,
		want: "a speed from 0.1 to 16 with up to 3 decimal places, such as 0.5 or 2"}
	keys, ok := r.curve(tl, p, v, kind, 1<<30)
	if !ok {
		return false
	}
	for i, k := range keys {
		kp := p
		if _, keyed := v.([]any); keyed {
			kp = p.index(i).child("value")
		}
		if math.Abs(k.Value*speedUnit-math.Round(k.Value*speedUnit)) > 1e-6 {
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
	pc.Retime = ramp(keys, frames)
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
	at, s := 0.0, 0.0
	add := func(to, a, b float64) {
		pc := SpeedPiece{T0: at, L: to - at, A: a, B: b, S0: s}
		pc.End = s + pc.L*(a+b)/2
		rt.Pieces = append(rt.Pieces, pc)
		at, s = to, pc.End
	}
	if keys[0].Frame > 0 {
		add(float64(keys[0].Frame), keys[0].Value, keys[0].Value)
	}
	for i := 1; i < len(keys); i++ {
		a, b := keys[i-1].Value, keys[i].Value
		if keys[i].Ease == EaseHold {
			b = a
		}
		add(float64(keys[i].Frame), a, b)
	}
	last := keys[len(keys)-1].Value
	rt.Pieces = append(rt.Pieces, SpeedPiece{T0: at, L: 1, A: last, B: last, S0: s, End: math.Inf(1)})
	rt.Frames = int(math.Ceil(rt.Slot(float64(frames))))
	return rt
}
