package project

import (
	"math"
)

// A `pitch` effect shifts the pitch of a clip's sound, with or without keeping the pitch that the clip's speed would
// change. Semitones are written with up to 2 decimals, so the factor is exact in the graph's text.
const (
	// MaxPitchSemitones bounds the shift in either direction.
	MaxPitchSemitones = 12
	// pitchUnit makes semitones whole hundredths.
	pitchUnit = 100
	// MaxPitchSeconds bounds the sound that one pitch stage works on, both the clip's length and its source range.
	MaxPitchSeconds = 3600
)

// PitchLimits is the one table of what a pitched clip accepts. Inside it, a 0.3 s tone burst that goes through the
// real filter is placed within MaxDelayMS of 1 s over the speed, and its peak is between
// MinLevel and MaxLevel times the source's amplitude. Those figures are the fixture's: other sound can differ. The bounds are the measured worst case of a sweep of
// Settings settings (a dense grid and seeded random ones), with room for the settings it did not draw; the sweep test
// fails when any setting passes a bound or the Measured values are below what it finds. Outside it the rubberband filter smears or moves short sound (at 8 kHz a
// shift of -24 delayed a burst by 198 ms; at speed 16 it lost 24 dB), so `check` refuses.
var PitchLimits = struct {
	// MinRate is the lowest output audio rate; rubberband's window is a fixed number of samples, so a low rate makes
	// it long in time.
	MinRate int
	// MinSpeed and MaxSpeed bound every speed of a clip with pitch, a ramp's keys included.
	MinSpeed, MaxSpeed float64
	// MaxDelayMS is the most that the burst moves, early or late, in milliseconds.
	MaxDelayMS float64
	// MinLevel and MaxLevel bound the burst's peak against the source's amplitude, 0.4.
	MinLevel, MaxLevel float64
	// MeasuredDelayMS, MeasuredMinLevel and MeasuredMaxLevel are the worst case that the sweep found over Settings
	// settings; the bounds above leave room for settings the sweep did not draw.
	MeasuredDelayMS, MeasuredMinLevel, MeasuredMaxLevel float64
	Settings                                            int
	// HighBurstHz is the tone of a burst near the top of the band, which the sweep's bounds do not cover. At 48 kHz and
	// speed 2, a burst of it with keep and HighSemitones peaks at HighKeepLevel times the source's amplitude, and the
	// same speed without pitch peaks at HighTapeLevel, because tape speed moves it past half the sample rate.
	HighBurstHz                  int
	HighSemitones                float64
	HighKeepLevel, HighTapeLevel float64
}{MinRate: 44100, MinSpeed: 0.7, MaxSpeed: 2, MaxDelayMS: 80, MinLevel: 0.5, MaxLevel: 2,
	MeasuredDelayMS: 55, MeasuredMinLevel: 0.76, MeasuredMaxLevel: 1.8, Settings: 2060, HighBurstHz: 15000, HighSemitones: 3, HighKeepLevel: 1.07, HighTapeLevel: 0.24}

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
	lim := PitchLimits
	if tl.AudioRate < lim.MinRate {
		r.d.errorf(CodeEffect, p, "pitch needs an audio rate of at least %d Hz; the output's is %d", lim.MinRate, tl.AudioRate)
		return false
	}
	if rt := pc.Retime; rt != nil && !rt.within(lim.MinSpeed, lim.MaxSpeed) {
		r.d.errorf(CodeEffect, p, "pitch works on a clip whose speed is from %g to %g, a ramp's keys included", lim.MinSpeed, lim.MaxSpeed)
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

// within reports whether every speed of the retime, a ramp's keys included, is from lo to hi.
func (rt *Retime) within(lo, hi float64) bool {
	in := func(v float64) bool { return v >= lo-1e-9 && v <= hi+1e-9 }
	if rt.P > 0 {
		return in(float64(rt.P) / float64(rt.Q))
	}
	for _, pc := range rt.Pieces {
		if !in(float64(pc.A)/speedUnit) || !in(float64(pc.B)/speedUnit) {
			return false
		}
	}
	return true
}

// SamplesMS converts a count of samples at the given rate to milliseconds. The table's bounds, the sweep that measures
// them and the guide all count time with it, so no place assumes a rate.
func SamplesMS(samples int, rate int) float64 { return float64(samples) * 1000 / float64(rate) }
