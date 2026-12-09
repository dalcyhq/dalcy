package inspect

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// Status is the result of one check.
type Status string

const (
	StatusPass Status = "pass"
	StatusWarn Status = "warn"
	StatusFail Status = "fail"
)

const (
	// aacFrame is how much longer than the picture an AAC stream may be, on top of one video frame.
	aacFrame = 0.021
	// audibleDB is the peak at which a source counts as playing sound.
	audibleDB = -30.0
)

// Check is one comparison of a render with its timeline.
type Check struct {
	Name    string `json:"name"`
	Status  Status `json:"status"`
	Message string `json:"message"`
}

// Report is the outcome of Verify. Pass is false when any check failed; warnings do not fail it.
type Report struct {
	File     string       `json:"file"`
	Pass     bool         `json:"pass"`
	Checks   []Check      `json:"checks"`
	Measured *Measurement `json:"measured"`
}

func (r *Report) add(name string, status Status, format string, args ...any) {
	r.Checks = append(r.Checks, Check{Name: name, Status: status, Message: fmt.Sprintf(format, args...)})
	if status == StatusFail {
		r.Pass = false
	}
}

// expect records a failing check when ok is false, and a passing one otherwise.
func (r *Report) expect(ok bool, name, format string, args ...any) {
	status := StatusFail
	if ok {
		status = StatusPass
	}
	r.add(name, status, format, args...)
}

// Verify compares the measurement m of file with what tl says a render of it should be. tl and m must not be nil.
func Verify(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, file string, m *Measurement) (*Report, error) {
	r := &Report{File: file, Pass: true, Measured: m}
	frame := 1 / float64(tl.FPS)
	want := float64(tl.Frames()) * frame

	r.expect(math.Abs(m.Duration-want) <= frame+1e-6, "video_length",
		"picture is %.3fs; the timeline is %.3fs", m.Duration, want)
	r.expect(math.Abs(m.AudioDuration-want) <= frame+aacFrame, "audio_length",
		"sound is %.3fs; the timeline is %.3fs", m.AudioDuration, want)
	r.expect(m.Frames == tl.Frames(), "frame_count", "%d frames; the timeline has %d", m.Frames, tl.Frames())

	got := fmt.Sprintf("%s %g fps %s, %s %d Hz", m.Size, m.FPS, m.VideoCodec, m.AudioCodec, m.SampleRate)
	expected := fmt.Sprintf("%dx%d %d fps %s, %s %d Hz", tl.Width, tl.Height, tl.FPS, tl.Output.VideoCodec,
		tl.Output.AudioCodec, tl.AudioRate)
	r.expect(got == expected, "format", "file is %s; output says %s", got, expected)

	r.checkBlack(tl, m)
	if err := r.checkSilence(ctx, tools, tl, m); err != nil {
		return nil, err
	}
	r.checkCuts(tl, m)
	return r, nil
}

// checkBlack warns about black picture under a clip. Every frame of a one-track timeline belongs to a clip.
func (r *Report) checkBlack(tl *project.Timeline, m *Measurement) {
	found := false
	for _, s := range m.Black {
		for _, c := range tl.Clips() {
			from, to := overlap(tl, c, s)
			if to-from >= RangeSeconds-1e-6 {
				found = true
				r.add("black", StatusWarn, "black picture from %.2fs to %.2fs, where clip %s plays", from, to, clipName(c))
			}
		}
	}
	if !found {
		r.add("black", StatusPass, "no black picture of %gs or more", RangeSeconds)
	}
}

// checkSilence warns about silence where the clip's source, at the same time, has sound.
func (r *Report) checkSilence(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, m *Measurement) error {
	found := false
	for _, s := range m.Silence {
		for _, c := range tl.Clips() {
			from, to := overlap(tl, c, s)
			if !c.Audio || to-from < RangeSeconds-1e-6 {
				continue
			}
			// Source times count from the first picture frame, as in the render; ffmpeg seeks from the file's start.
			var offset float64
			if c.Info != nil && c.Info.Video != nil {
				offset = c.Info.Video.StartTime - c.Info.StartTime
			}
			sourceFrom := float64(c.In-c.Start)/float64(tl.FPS) + from + offset
			// Sound that would start before the file does is silence the render added.
			length := to - from + min(0, sourceFrom)
			if length <= 0 {
				continue
			}
			peak, err := sourcePeak(ctx, tools, tl.Dir, c.File, max(0, sourceFrom), length)
			if err != nil {
				return err
			}
			if peak < audibleDB {
				continue
			}
			found = true
			r.add("silence", StatusWarn, "silent from %.2fs to %.2fs, where clip %s has sound up to %.1f dB",
				from, to, clipName(c), peak)
		}
	}
	if !found {
		r.add("silence", StatusPass, "no silence where a source has sound")
	}
	return nil
}

// checkCuts warns when no cut is seen where the timeline cuts from one media file to another.
func (r *Report) checkCuts(tl *project.Timeline, m *Measurement) {
	clips := tl.Clips()
	frame := 1 / float64(tl.FPS)
	found := false
	for i := 1; i < len(clips); i++ {
		if clips[i-1].File == clips[i].File {
			continue
		}
		at := float64(clips[i].Start) * frame
		seen := false
		for _, cut := range m.Cuts {
			seen = seen || math.Abs(cut-at) <= frame+1e-6
		}
		if !seen {
			found = true
			r.add("cuts", StatusWarn, "no cut seen at %.2fs, where clip %s starts", at, clipName(clips[i]))
		}
	}
	if !found {
		r.add("cuts", StatusPass, "a cut is seen at every change of media")
	}
}

// overlap returns the part of s, in timeline seconds, that falls under clip c; to is below from when none does.
func overlap(tl *project.Timeline, c *project.PlacedClip, s Span) (float64, float64) {
	fps := float64(tl.FPS)
	return max(s.From, float64(c.Start)/fps), min(s.To, float64(c.End())/fps)
}

var maxVolumeRe = regexp.MustCompile(`max_volume: (\S+) dB`)

// sourcePeak returns the loudest sample, in dB, of one range of a media file's sound.
func sourcePeak(ctx context.Context, tools *ffmpeg.Tools, dir, file string, from, length float64) (float64, error) {
	// The range is cut inside the filter chain: -ss and -t on the output would apply after volumedetect.
	cmd := exec.CommandContext(ctx, tools.FFmpeg, "-hide_banner", "-nostdin", "-nostats", "-i", file, "-map", "0:a:0",
		"-af", fmt.Sprintf("atrim=start=%.6f:duration=%.6f,volumedetect", from, length), "-f", "null", "-")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return 0, fmt.Errorf("failed to measure the sound of %s: %w: %s", file, err, lines[len(lines)-1])
	}
	m := maxVolumeRe.FindSubmatch(out)
	if m == nil {
		return number("-inf"), nil // no samples in the range
	}
	return number(string(m[1])), nil
}
