package project

import (
	"math"
)

// A `pitch` effect shifts the pitch of a clip's sound, with or without keeping the pitch that the clip's speed would
// change. Semitones are written with up to 2 decimals, so the factor is exact in the graph's text.
const (
	// MaxPitchSemitones bounds the shift in either direction; the pitch factor is then between 1/4 and 4.
	MaxPitchSemitones = 24
	// pitchUnit makes semitones whole hundredths.
	pitchUnit = 100
	// MaxPitchSeconds bounds the sound that one pitch stage works on, both the clip's length and its source range.
	MaxPitchSeconds = 3600
	// PitchDelayMS is the most that rubberband holds the sound back from the picture, in milliseconds.
	PitchDelayMS = 20
)

// Pitch is the pitch effect of a clip. Semitones moves the pitch up (above 0) or down. Keep stops the clip's speed
// from changing the pitch: the sound then plays at the speed with the source's pitch, instead of like tape.
type Pitch struct {
	Semitones float64
	Keep      bool
}

// Factor returns the pitch ratio of the shift: 2 for an octave up.
func (p *Pitch) Factor() float64 { return math.Exp2(p.Semitones / 12) }

// SoundChanged reports whether the clip's sound at a time is not the source's sound at the same time, because the
// clip is retimed or pitched. Every stage and check that compares or places sound asks this one function.
func (c *PlacedClip) SoundChanged() bool { return c.Retime != nil || c.Pitch != nil }

// pitch reads a `pitch` effect: `semitones` (default 0) and `keep` (default false). It must change the sound: a shift
// other than 0, or keep on a clip with a constant speed.
func (r *resolver) pitch(tl *Timeline, p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	if !r.onlyFields(p, fields, fieldSets["pitch"]...) {
		return false
	}
	if !pc.Audio {
		r.d.errorf(CodeEffect, p, "the clip plays no sound to shift")
		return false
	}
	pt := &Pitch{}
	if v, set := fields["semitones"]; set {
		n, good := number(v)
		if !good || math.Abs(n) > MaxPitchSemitones || math.Abs(n*pitchUnit-math.Round(n*pitchUnit)) > 1e-6 {
			r.d.errorf(CodeEffect, p.child("semitones"), "write semitones from -%d to %d with up to 2 decimal places", MaxPitchSemitones, MaxPitchSemitones)
			return false
		}
		pt.Semitones = math.Round(n*pitchUnit) / pitchUnit
	}
	if v, set := fields["keep"]; set {
		keep, good := v.(bool)
		if !good {
			r.d.errorf(CodeEffect, p.child("keep"), "write true or false")
			return false
		}
		pt.Keep = keep
	}
	if pt.Keep && (pc.Retime == nil || pc.Retime.P == 0) {
		r.d.errorf(CodeEffect, p.child("keep"), "keep needs a clip with a constant speed; a clip with no speed has no pitch change to keep, and a speed ramp keeps tape pitch")
		return false
	}
	if !pt.Keep && pt.Semitones == 0 {
		r.d.errorf(CodeEffect, p, "write semitones other than 0, or keep: true")
		return false
	}
	limit := MaxPitchSeconds * tl.FPS
	if pc.Length() > limit || pc.Out-pc.In > limit {
		r.d.errorf(CodeEffect, p, "pitch works on at most %d seconds of sound; this clip plays %d frames from %d source frames, over %d", MaxPitchSeconds, pc.Length(), pc.Out-pc.In, limit)
		return false
	}
	pc.Pitch = pt
	return true
}

// PitchSemitonesRange returns the limits of `semitones`, for the guide.
func PitchSemitonesRange() (lo, hi int) { return -MaxPitchSemitones, MaxPitchSemitones }
