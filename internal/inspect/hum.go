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
	// humDrop is the fall in dB of the hum that the notches must give. A Q 30 notch measured 18 dB through a band of
	// the same width.
	humDrop = 12.0
	// humAbsentDB is the band level under which the source has no hum to remove.
	humAbsentDB = -70.0
)

var rmsRe = regexp.MustCompile(`RMS level dB: (\S+)`)

// bandLevel returns the RMS level, in dB, of one range of a file's sound inside a band of Q q around freq Hz.
func bandLevel(ctx context.Context, tools *ffmpeg.Tools, dir, file string, from, length, freq, q float64) (float64, error) {
	cmd := exec.CommandContext(ctx, tools.FFmpeg, "-hide_banner", "-nostdin", "-nostats", "-i", file, "-map", "0:a:0", "-af",
		fmt.Sprintf("atrim=start=%.6f:duration=%.6f,bandpass=f=%g:t=q:w=%g,astats=measure_overall=RMS_level:measure_perchannel=none",
			from, length, freq, q), "-f", "null", "-")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return 0, fmt.Errorf("failed to measure the sound of %s: %w: %s", file, err, lines[len(lines)-1])
	}
	found := rmsRe.FindAllSubmatch(out, -1)
	if found == nil {
		return math.Inf(-1), nil // no samples in the range
	}
	return number(string(found[len(found)-1][1])), nil
}

// checkHum warns when a clip's `hum` notches did not lower the hum in the render. For each stretch of the clip that
// is alone (no other clip has sound), is not retimed, is outside its fades and lasts humSpan, it compares the
// source's loudest notch band with the same band in the render. The clip's own volume is taken out of the fall; a
// level set by a track or by `duck` is not, which can only hide a warning. It adds nothing when no clip has `hum`.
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
		for _, s := range under(tl, c, parts) {
			if s.To-s.From < humSpan || mixedWith(tl, c, s.Span) {
				continue
			}
			measured = true
			// The notch band that is loudest in the source, its level there and the render's level in it.
			source, render := math.Inf(-1), 0.0
			for k := 1; k <= c.Hum.Harmonics; k++ {
				f, q, n := float64(k*c.Hum.Freq), c.Hum.Width, s.To-s.From
				before, err := bandLevel(ctx, tools, tl.Dir, c.File, float64(c.In-c.Start)/fps+s.From+c.SoundOffset, n, f, q)
				if err != nil {
					return err
				}
				if before <= source {
					continue
				}
				source = before
				if render, err = bandLevel(ctx, tools, "", out, s.From+s.shift, n, f, q); err != nil {
					return err
				}
			}
			if fall := source + quietest(tl, c, s.From, s.To) - render; source < humAbsentDB {
				r.add(CheckHum, StatusWarn, "clip %s has no hum at %d Hz or its multiples in the source (loudest band %.1f dB); is freq right?",
					c.Name(), c.Hum.Freq, source)
				warned = true
			} else if fall < humDrop {
				r.add(CheckHum, StatusWarn, "clip %s: the hum fell %.1f dB; the notches should give at least %g dB", c.Name(), fall, humDrop)
				warned = true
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

// mixedWith reports whether another clip with sound plays during s, in base times.
func mixedWith(tl *project.Timeline, c *project.PlacedClip, s Span) bool {
	for _, o := range tl.Clips() {
		if from, to := overlap(tl, o, s); o != c && o.Audio && to > from {
			return true
		}
	}
	return false
}
