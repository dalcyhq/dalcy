package inspect

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

const (
	// humSpan is the shortest stretch, in seconds, that the hum check measures.
	humSpan = 1.0
	// humDrop is the fall in dB of the hum that the notches must give. In the pinned ffmpeg a pure tone through a
	// Q 5 to 100 notch, measured after the notch has settled in a Q 10 band, falls 17 to 31 dB; no notch gives 0.
	humDrop = 10.0
	// humAbsentDB is the band level under which the source has no hum to remove.
	humAbsentDB = -70.0
	// humBandQ is the Q of the band the check measures. It is fixed, and not the notch's Q: a Q 100 band settles
	// so slowly that a one second window of a working Q 100 notch falls only 4.9 dB.
	humBandQ = 10.0
	// humSettle times the notch's own time constant, Q/(pi*freq) seconds, that the check waits from the start of the
	// source file before it measures: the notch is still ringing from the file's first sample until then (a Q 30
	// notch at 50 Hz measured over the first second falls only 11 dB).
	humSettle = 2.0
)

var rmsRe = regexp.MustCompile(`RMS level dB: (\S+)`)

// astatsOutput runs the filters af on a file's first sound stream, to a null output, and returns what ffmpeg printed.
func astatsOutput(ctx context.Context, tools *ffmpeg.Tools, dir, file, af string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, tools.FFmpeg, "-hide_banner", "-nostdin", "-nostats", "-i", file, "-map", "0:a:0", "-af", af, "-f", "null", "-")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return nil, fmt.Errorf("failed to measure the sound of %s: %w: %s", file, err, lines[len(lines)-1])
	}
	return out, nil
}

// rmsLevels returns the RMS levels, in dB, that the astats filter at the end of the filters af puts out for a file's
// first sound stream, in the order astats prints them. A level that is not a number reads -120.
func rmsLevels(ctx context.Context, tools *ffmpeg.Tools, dir, file, af string) ([]float64, error) {
	out, err := astatsOutput(ctx, tools, dir, file, af)
	if err != nil {
		return nil, err
	}
	var levels []float64
	for _, m := range rmsRe.FindAllSubmatch(out, -1) {
		levels = append(levels, number(string(m[1])))
	}
	return levels, nil
}

// bandLevel returns the RMS level, in dB, of one range of a file's sound inside a band of Q q around freq Hz.
func bandLevel(ctx context.Context, tools *ffmpeg.Tools, dir, file string, from, length, freq, q float64) (float64, error) {
	levels, err := rmsLevels(ctx, tools, dir, file, fmt.Sprintf("atrim=start=%.6f:duration=%.6f,bandpass=f=%g:t=q:w=%g,astats=measure_overall=RMS_level:measure_perchannel=none",
		from, length, freq, q))
	if err != nil || len(levels) == 0 {
		return math.Inf(-1), err // no samples in the range
	}
	return levels[len(levels)-1], nil
}

// checkHum warns when a clip's `hum` notches did not lower the hum in the render. It measures each stretch of the
// clip where no other clip has sound (the clip's span less every overlap), that is not retimed, is outside its fades,
// starts after the notch has settled and lasts humSpan. It compares the source's loudest notch band with the same
// band in the render. The clip's own volume is taken out of the fall; a level set by a track or by `duck` is not,
// which can only hide a warning. It adds nothing when no clip has `hum`.
func (r *Report) checkHum(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, file string) error {
	out, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	fps := float64(tl.FPS)
	parts := inBase(tl, []Span{{From: 0, To: float64(tl.Frames()) / fps}})[0]
	hummed, measured, warned := false, false, false
	for _, c := range tl.Clips() {
		if c.Hum == nil || c.Retime != nil {
			continue
		}
		hummed = true
		settle := humSettle * c.Hum.Width / (math.Pi * float64(c.Hum.Freq))
		for _, part := range under(tl, c, parts) {
			for _, iv := range alone(tl, c, part.Span) {
				source := float64(c.In-c.Start)/fps + iv.From + c.SoundOffset
				from := iv.From + max(0, settle-source)
				if iv.To-from < humSpan {
					continue
				}
				measured = true
				n, at := iv.To-from, source+from-iv.From
				// The notch band that is loudest in the source, its level there and the render's level in it.
				before, after := math.Inf(-1), 0.0
				for k := 1; k <= c.Hum.Harmonics; k++ {
					f := float64(k * c.Hum.Freq)
					level, err := bandLevel(ctx, tools, tl.Dir, c.File, at, n, f, humBandQ)
					if err != nil {
						return err
					}
					if level <= before {
						continue
					}
					before = level
					if after, err = bandLevel(ctx, tools, "", out, from+part.shift, n, f, humBandQ); err != nil {
						return err
					}
				}
				if fall := before + quietest(tl, c, from, iv.To) - after; before < humAbsentDB {
					r.add(CheckHum, StatusWarn, "clip %s has no hum at %d Hz or its multiples in the source (loudest band %.1f dB); is freq right?",
						c.Name(), c.Hum.Freq, before)
					warned = true
				} else if fall < humDrop {
					r.add(CheckHum, StatusWarn, "clip %s: the hum fell %.1f dB; the notches should give at least %g dB", c.Name(), fall, humDrop)
					warned = true
				}
			}
		}
	}
	switch {
	case !hummed:
	case !measured:
		r.add(CheckHum, StatusPass, "no stretch of %gs or more that is alone to measure", humSpan)
	case !warned:
		r.add(CheckHum, StatusPass, "the hum fell by at least %g dB", humDrop)
	}
	return nil
}

// alone returns the parts of s, in base times, where no clip other than c plays sound.
func alone(tl *project.Timeline, c *project.PlacedClip, s Span) []Span {
	out := []Span{s}
	for _, o := range tl.Clips() {
		from, to := overlap(tl, o, s)
		if o == c || !o.Audio || to <= from {
			continue
		}
		var next []Span
		for _, p := range out {
			if p.From < from {
				next = append(next, Span{From: p.From, To: min(p.To, from)})
			}
			if p.To > to {
				next = append(next, Span{From: max(p.From, to), To: p.To})
			}
		}
		out = next
	}
	return out
}
