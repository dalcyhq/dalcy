package inspect

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

const (
	// panSpan is the length in seconds of the stretch that the pan check measures.
	panSpan = 0.5
	// panTolerance is how far in dB the change of the two sides' level difference may be from the pan's.
	panTolerance = 2.0
	// panCap is the largest difference in dB between the sides that the check compares. A hard pan has an endless
	// one (a silent side), so both the pan's and the measured change stop here.
	panCap = 30.0
	// panSourceFloor is the level in dB that each side of the source must reach. A source side under it, or silent, has
	// no level to compare, so the stretch is not measured.
	panSourceFloor = -60.0
	// panSamples is how many points of the pan curve are averaged over one stretch.
	panSamples = 8
)

// panTimes returns the clip's first, middle and last pan keys as seconds on the timeline. A pan with one key holds
// all along the clip, so its times are the clip's start, middle and end.
func panTimes(tl *project.Timeline, c *project.PlacedClip) []float64 {
	first, last := c.Pan[0].Frame, c.Pan[len(c.Pan)-1].Frame
	if len(c.Pan) == 1 {
		first, last = 0, c.Length()
	}
	var out []float64
	for _, f := range []int{first, (first + last) / 2, last} {
		if t := float64(c.Start+f) / float64(tl.FPS); !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// panChange returns, in dB, how much a pan moves the level of the left side over the right in the stretch of the given
// length that starts at a time on the timeline: the energies of the gains, averaged over the curve's points.
func panChange(tl *project.Timeline, c *project.PlacedClip, from, length float64) float64 {
	var left, right float64
	for i := range panSamples {
		frame := (from+length*(float64(i)+0.5)/panSamples)*float64(tl.FPS) - float64(c.Start)
		l, r := project.PanGains(c.Pan.At(frame))
		left, right = left+l*l, right+r*r
	}
	return clampDB(10 * math.Log10(left/right))
}

// clampDB keeps a difference in dB, which is endless when a side is silent, within the cap.
func clampDB(db float64) float64 {
	if math.IsNaN(db) {
		return 0
	}
	return math.Max(-panCap, math.Min(panCap, db))
}

// sides returns the RMS level of the left and right side of a file's sound over one range. Sound of one channel counts
// as both sides. ok is false when the range has no samples to measure.
func sides(ctx context.Context, tools *ffmpeg.Tools, dir, file string, from, length float64) (left, right float64, ok bool, err error) {
	levels, err := rmsLevels(ctx, tools, dir, file, fmt.Sprintf(
		"atrim=start=%.6f:duration=%.6f,aformat=channel_layouts=stereo,astats=measure_overall=none:measure_perchannel=RMS_level",
		from, length))
	if err != nil || len(levels) != 2 {
		return 0, 0, false, err
	}
	return levels[0], levels[1], true, nil
}

// checkPan warns when a clip's `pan` did not move the sound as its keys say. At its first, middle and last key it
// measures a stretch of panSpan seconds where no other clip has sound, outside the clip's fades. The left level less the
// right level in the render, less the same in the source, is the change the pan made; it must be within panTolerance dB
// of what the curve gives. A fade, the volume, a duck or the limiter lowers both sides alike and drops out of the
// difference. A retimed clip, a source side under panSourceFloor and a key with no stretch of its own are not measured,
// and the report says so. It adds nothing when no clip moves its sound.
func (r *Report) checkPan(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, file string) error {
	out, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	fps := float64(tl.FPS)
	parts := inBase(tl, []Span{{From: 0, To: float64(tl.Frames()) / fps}})[0]
	panned, measured, warned, skipped := false, 0, false, 0
	for _, c := range tl.Clips() {
		if !c.Audio || !slices.ContainsFunc(c.Pan, func(k project.Key) bool { return k.Value != 0 }) {
			continue
		}
		panned = true
		if c.Retime != nil {
			skipped++
			continue
		}
		for _, t := range panTimes(tl, c) {
			done := false
			for _, part := range under(tl, c, parts) {
				for _, iv := range alone(tl, c, part.Span) {
					if done || t < iv.From || t > iv.To || iv.To-iv.From < panSpan {
						continue
					}
					from := math.Max(iv.From, math.Min(t-panSpan/2, iv.To-panSpan))
					source := float64(c.In-c.Start)/fps + from + c.SoundOffset
					sl, sr, ok, err := sides(ctx, tools, tl.Dir, c.File, source, panSpan)
					if err != nil {
						return err
					}
					if !ok || min(sl, sr) < panSourceFloor {
						continue
					}
					rl, rr, ok, err := sides(ctx, tools, "", out, from+part.shift, panSpan)
					if err != nil {
						return err
					}
					if !ok {
						continue
					}
					done = true
					measured++
					got, want := clampDB((rl-rr)-(sl-sr)), panChange(tl, c, from, panSpan)
					if math.Abs(got-want) > panTolerance {
						r.add(CheckPan, StatusWarn, "clip %s at %.2fs: the pan moved the sides by %+.1f dB; its keys give %+.1f dB",
							c.Name(), from+panSpan/2, got, want)
						warned = true
					}
				}
			}
			if !done {
				skipped++
			}
		}
	}
	switch {
	case !panned, warned:
	case measured == 0:
		r.add(CheckPan, StatusPass, "not measured: no stretch of %gs that plays alone with sound on both sides of the source", panSpan)
	default:
		r.add(CheckPan, StatusPass, "the pan moved the sides as its keys say in %d stretches (%d keys not measured)", measured, skipped)
	}
	return nil
}
