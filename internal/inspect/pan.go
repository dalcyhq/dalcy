package inspect

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

const (
	// panSpan is the length in seconds of the stretch that the pan check measures.
	panSpan = 0.5
	// panTolerance is how far in dB the render's left to right level difference may be from the pan's.
	panTolerance = 2.0
	// panCap is the largest difference in dB between the sides that the check compares. A hard pan has an endless
	// one (a silent side), so both the pan's and the measured difference stop here.
	panCap = 30.0
	// panSourceFloor is the level in dB that the source must reach. A source under it is silence, with no level to
	// compare, so the stretch is not measured.
	panSourceFloor = -60.0
	// panRenderFloor is the level in dB that the louder side of the render must reach, or the stretch is not measured.
	panRenderFloor = -90.0
	// panMinSpan is the shortest stretch the check measures. It halves panSpan until the pan is flat in the stretch.
	panMinSpan = 0.125
	// panFlat is how far in dB the change that the pan gives may move over a stretch (see panRange). The signal's
	// energy can be uneven over a stretch, so a stretch is measured only where it hardly matters where the sound is.
	panFlat = 1.0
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

// panRange returns the spread in dB of the change that the pan gives over a stretch: how far the change moves while
// the stretch plays. The change is steady between keys or moves one way, so its ends are at the stretch's ends and at
// the keys inside it, just before a key too for a hold, which steps. A pan that goes up and comes back has equal
// halves and still a wide range.
func panRange(tl *project.Timeline, c *project.PlacedClip, from, length float64) float64 {
	first := from*float64(tl.FPS) - float64(c.Start)
	last := first + length*float64(tl.FPS)
	points := []float64{first, last}
	for _, k := range c.Pan {
		if f := float64(k.Frame); f > first && f < last {
			points = append(points, f, f-1e-6)
		}
	}
	low, high := math.Inf(1), math.Inf(-1)
	for _, frame := range points {
		l, r := project.PanGains(c.Pan.At(frame))
		change := clampDB(20 * math.Log10(l/r))
		low, high = math.Min(low, change), math.Max(high, change)
	}
	return high - low
}

// clampDB keeps a difference in dB, which is endless when a side is silent, within the cap.
func clampDB(db float64) float64 {
	if math.IsNaN(db) {
		return 0
	}
	return math.Max(-panCap, math.Min(panCap, db))
}

// levels returns the RMS level of the two channels of a file's sound over one range, after the filter mix (a pan filter
// that makes the two channels, or empty to keep the file's sides). Sound of one channel counts as both sides. ok is false
// when the range has no samples to measure.
func levels(ctx context.Context, tools *ffmpeg.Tools, dir, file string, from, length float64, mix string) (first, second float64, ok bool, err error) {
	af := fmt.Sprintf("atrim=start=%.6f:duration=%.6f,aformat=channel_layouts=stereo,", from, length)
	if mix != "" {
		af += mix + ","
	}
	l, err := rmsLevels(ctx, tools, dir, file, af+"astats=measure_overall=none:measure_perchannel=RMS_level")
	if err != nil || len(l) != 2 {
		return 0, 0, false, err
	}
	return l[0], l[1], true, nil
}

// peakRe finds the peak level that astats prints.
var peakRe = regexp.MustCompile(`Peak level dB: (\S+)`)

// identicalSides reports whether the two channels of a file's sound over one range are the same samples: their
// difference has a peak of -inf. Sound of one channel is the same on both sides. A gain that both sides share can then
// not change the render's balance, however it moves, and nothing else can be said for a source whose sides differ.
func identicalSides(ctx context.Context, tools *ffmpeg.Tools, dir, file string, from, length float64) (bool, error) {
	out, err := astatsOutput(ctx, tools, dir, file, fmt.Sprintf(
		"atrim=start=%.6f:duration=%.6f,aformat=channel_layouts=stereo,pan=mono|c0=c0-c1,astats=measure_overall=Peak_level:measure_perchannel=none",
		from, length))
	if err != nil {
		return false, err
	}
	found := peakRe.FindAllSubmatch(out, -1)
	return found != nil && string(found[len(found)-1][1]) == "-inf", nil
}

// checkPan warns when a clip's `pan` did not move the sound as its keys say. At its first, middle and last key it
// measures a stretch where no other clip has sound, outside the clip's fades, and where the pan's change is flat. The
// judge is the balance of the render: its left level less its right level, in dB, against what the pan's keys give
// (project.PanGains). A gain that both sides share, such as the volume, a fade, a duck, EQ or the limiter, does not move
// the balance, so none of them can cause a warning. That holds only when the source's two sides are the same samples
// (see identicalSides); a source whose sides differ in any sample, a source under panSourceFloor, a render under panRenderFloor, a clip
// with a speed and a key with no such stretch are not measured, and the report says so. It adds nothing when no clip
// moves its sound.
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
			found, err := r.panStretch(ctx, tools, tl, c, t, parts, out, &measured, &warned)
			if err != nil {
				return err
			}
			if !found {
				skipped++
			}
		}
	}
	switch {
	case !panned, warned:
	case measured == 0:
		r.add(CheckPan, StatusPass, "not measured: no stretch of %g to %gs that plays alone, has a flat pan and sound on both sides of the source",
			panMinSpan, panSpan)
	default:
		r.add(CheckPan, StatusPass, "the render's balance is what the pan's keys say in %d stretches (%d keys not measured)", measured, skipped)
	}
	return nil
}

// panStretch measures one stretch of clip c that holds time t (seconds on the timeline) and plays alone, and reports
// whether it found one, and the error of a measurement that failed. The stretch is the longest of panSpan,
// panSpan/2, ... down to panMinSpan in which the pan's change is flat (see panFlat). A stretch whose source is not the
// same samples on both sides, or is under panSourceFloor, is not measured.
func (r *Report) panStretch(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip,
	t float64, parts []baseSpan, out string, measured *int, warned *bool) (bool, error) {
	fps := float64(tl.FPS)
	for span := panSpan; span >= panMinSpan; span /= 2 {
		for _, part := range under(tl, c, parts) {
			for _, iv := range alone(tl, c, part.Span) {
				if t < iv.From || t > iv.To || iv.To-iv.From < span {
					continue
				}
				from := math.Max(iv.From, math.Min(t-span/2, iv.To-span))
				if panRange(tl, c, from, span) > panFlat {
					continue
				}
				source := float64(c.In-c.Start)/fps + from + c.SoundOffset
				same, err := identicalSides(ctx, tools, tl.Dir, c.File, source, span)
				if err != nil || !same {
					return false, err
				}
				level, _, ok, err := levels(ctx, tools, tl.Dir, c.File, source, span, "")
				if err != nil || !ok || level < panSourceFloor {
					return false, err
				}
				rl, rr, ok, err := levels(ctx, tools, "", out, from+part.shift, span, "")
				if err != nil || !ok || math.Max(rl, rr) < panRenderFloor {
					return false, err
				}
				*measured++
				got, want := clampDB(rl-rr), panChange(tl, c, from, span)
				if math.Abs(got-want) > panTolerance {
					r.add(CheckPan, StatusWarn, "clip %s at %.2fs: the render's left level is %+.1f dB over its right; the pan's keys give %+.1f dB",
						c.Name(), from+span/2, got, want)
					*warned = true
				}
				return true, nil
			}
		}
	}
	return false, nil
}
