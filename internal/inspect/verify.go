package inspect

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"regexp"
	"slices"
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

func (r *Report) add(name CheckName, status Status, format string, args ...any) {
	r.Checks = append(r.Checks, Check{Name: string(name), Status: status, Message: fmt.Sprintf(format, args...)})
	if status == StatusFail {
		r.Pass = false
	}
}

// expect records a failing check when ok is false, and a passing one otherwise.
func (r *Report) expect(ok bool, name CheckName, format string, args ...any) {
	status := StatusPass
	if !ok {
		status = catalogStatus(name)
	}
	r.add(name, status, format, args...)
}

// checkAudioLength compares the sound of m with want seconds, both by its decoded samples and by its timestamps. A
// stream whose last packets carry collapsed timestamps decodes to its full length but plays short. A file that gives no
// length by timestamps fails: its sound could play short. dalcy's renders always give one.
func (r *Report) checkAudioLength(m *Measurement, want, frame float64, of string) {
	tolerance := lengthFrames*frame + aacFrame
	if m.AudioPlayed <= 0 {
		r.expect(false, CheckAudioLength, "sound is %.3fs; its length by timestamps is not measured, as the file gives "+
			"none; %s is %.3fs", m.AudioDuration, of, want)
		return
	}
	ok := math.Abs(m.AudioDuration-want) <= tolerance && math.Abs(m.AudioPlayed-want) <= tolerance
	r.expect(ok, CheckAudioLength, "sound is %.3fs (%.3fs by its timestamps); %s is %.3fs",
		m.AudioDuration, m.AudioPlayed, of, want)
}

// Verify compares the measurement m of file with what tl says a render of it should be. tl and m must not be nil.
func Verify(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, file string, m *Measurement) (*Report, error) {
	r := &Report{File: file, Pass: true, Measured: m}
	if tl.Output.Copy {
		return r, r.verifyCopy(ctx, tools, tl, file, m)
	}
	frame := 1 / float64(tl.FPS)
	want := float64(tl.Frames()) * frame

	r.expect(math.Abs(m.Duration-want) <= lengthFrames*frame+1e-6, CheckVideoLength,
		"picture is %.3fs; the timeline is %.3fs", m.Duration, want)
	r.checkAudioLength(m, float64(tl.SoundFrames())*frame, frame, "the timeline's mix")
	r.expect(m.Frames == tl.Frames(), CheckFrameCount, "%d frames; the timeline has %d", m.Frames, tl.Frames())

	got := fmt.Sprintf("%s %g fps %s, %s %d Hz %d ch", m.Size, m.FPS, m.VideoCodec, m.AudioCodec, m.SampleRate, m.Channels)
	vc, _ := project.LookupVideo(tl.Output.VideoCodec)
	ac, _ := project.LookupAudio(tl.Output.AudioCodec)
	// The loader refused a format the table does not allow, so a zero format here only makes the check fail.
	af, _ := ac.Output(tl.AudioRate)
	expected := fmt.Sprintf("%dx%d %d fps %s, %s %d Hz %d ch", tl.Width, tl.Height, tl.FPS, vc.ProbeName,
		ac.ProbeName, af.Rate, af.Channels)
	r.expect(got == expected, CheckFormat, "file is %s; output says %s", got, expected)
	r.checkContainer(tl, m)
	if p, ok := vc.LookupProfile(tl.Output.Profile); ok && len(vc.Profiles) > 0 {
		r.checkProfile(tl, m, vc, p)
	}

	r.checkBlack(tl, m)
	if err := r.checkSilence(ctx, tools, tl, m); err != nil {
		return nil, err
	}
	r.checkCuts(tl, m)
	if err := r.checkHum(ctx, tools, tl, file); err != nil {
		return nil, err
	}
	if err := r.checkKeys(ctx, tools, tl); err != nil {
		return nil, err
	}
	if err := r.checkGradeEffects(ctx, tools, tl); err != nil {
		return nil, err
	}
	if err := r.checkWindows(ctx, tools, tl); err != nil {
		return nil, err
	}
	if err := r.checkMattes(ctx, tools, tl); err != nil {
		return nil, err
	}
	if err := r.checkNoise(ctx, tools, tl); err != nil {
		return nil, err
	}
	if err := r.checkSharpness(ctx, tools, tl); err != nil {
		return nil, err
	}
	if err := r.checkBlend(ctx, tools, tl); err != nil {
		return nil, err
	}
	if err := r.checkCompress(ctx, tools, tl); err != nil {
		return nil, err
	}
	r.checkLoudness(tl, m)
	return r, nil
}

// checkContainer fails when the file's container is not the one its extension names, and warns when an H.265 MP4 has
// a tag QuickTime does not play. An extension that is none of the known containers has nothing to compare and passes.
func (r *Report) checkContainer(tl *project.Timeline, m *Measurement) {
	if c, ok := project.LookupContainer(tl.Output.Container); ok {
		r.expect(m.Container == c.Formats, CheckContainer, "file is %q; .%s should be %q", m.Container, c.Ext, c.Formats)
	} else {
		r.add(CheckContainer, StatusPass, "file is %q; .%s is not one of %s, so nothing is compared", m.Container,
			tl.Output.Container, strings.Join(project.ContainerExts(), ", "))
	}
	if vc, _ := project.LookupVideo(tl.Output.VideoCodec); vc.MP4Tag != "" && tl.Output.Container == "mp4" {
		status := StatusPass
		if m.VideoTag != vc.MP4Tag {
			status = StatusWarn
		}
		r.add(CheckCodecTag, status, "video tag is %q; %s in MP4 needs %q to play in QuickTime and Safari", m.VideoTag, vc.Name, vc.MP4Tag)
	}
}

// checkBlack warns about black picture where a clip should be visible: a media clip on any video track, or an
// image on the first. Gaps and color clips may be black.
func (r *Report) checkBlack(tl *project.Timeline, m *Measurement) {
	found := false
	for _, parts := range inBase(tl, m.Black) {
		for i, t := range tl.Tracks {
			for _, c := range t.Clips {
				visible := t.Kind == project.KindVideo && (c.Kind == project.ClipMedia || i == 0 && c.Kind == project.ClipImage)
				// A clip that is moved or see-through may rightly leave black.
				if !visible || c.Transformed() || len(c.Opacity) > 0 || len(c.Grades) > 0 || c.Key != nil || c.ShapeMask != nil {
					continue
				}
				seen := slices.DeleteFunc(under(tl, c, parts), func(s baseSpan) bool { return underColor(tl, i, s.From, s.To) })
				if length(seen) >= RangeSeconds-1e-6 {
					found = true
					from, to := extent(seen)
					r.add(CheckBlack, StatusWarn, "black picture from %.2fs to %.2fs, where clip %s plays", from, to, c.Name())
				}
			}
		}
	}
	if !found {
		r.add(CheckBlack, StatusPass, "no black picture of %gs or more under a clip", RangeSeconds)
	}
}

// underColor reports whether a color clip on a track above track i hides the whole range.
func underColor(tl *project.Timeline, i int, from, to float64) bool {
	fps := float64(tl.FPS)
	for _, t := range tl.Tracks[i+1:] {
		for _, c := range t.Clips {
			if t.Kind == project.KindVideo && c.Kind == project.ClipColor && !changed(c) &&
				float64(c.Start)/fps <= from+1e-6 && float64(c.End())/fps >= to-1e-6 {
				return true
			}
		}
	}
	return false
}

// checkSilence warns about silence where the clip's source, at the same time, has sound.
func (r *Report) checkSilence(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, m *Measurement) error {
	found := false
	for _, parts := range inBase(tl, m.Silence) {
		for _, c := range tl.Clips() {
			heard := under(tl, c, parts)
			// A retimed clip's sound is not the source's at the same time, so the two are not compared.
			if !c.Audio || c.SoundChanged() || length(heard) < RangeSeconds-1e-6 {
				continue
			}
			loudest := math.Inf(-1)
			for _, s := range heard {
				// ffmpeg counts from the file's start; the render counts from the clip's source time zero.
				sourceFrom := float64(c.In-c.Start)/float64(tl.FPS) + s.From + c.SoundOffset
				// Sound that would start before the file does is silence the render added.
				span := s.To - s.From + min(0, sourceFrom)
				if span <= 0 {
					continue
				}
				peak, err := sourcePeak(ctx, tools, tl.Dir, c.File, max(0, sourceFrom), span)
				if err != nil {
					return err
				}
				loudest = max(loudest, peak+quietest(tl, c, s.From, s.To))
			}
			if loudest < audibleDB {
				continue
			}
			found = true
			from, to := extent(heard)
			r.add(CheckSilence, StatusWarn, "silent from %.2fs to %.2fs, where clip %s has sound up to %.1f dB",
				from, to, c.Name(), loudest)
		}
	}
	if !found {
		r.add(CheckSilence, StatusPass, "no silence where a source has sound")
	}
	return nil
}

// checkCuts warns when no cut is seen where the first track cuts from one media file to another. A cut under any clip
// of a later video track except an image may be hidden and is not checked.
func (r *Report) checkCuts(tl *project.Timeline, m *Measurement) {
	clips := tl.Tracks[0].Clips
	frame := 1 / float64(tl.FPS)
	found := false
	for i := 1; i < len(clips); i++ {
		prev, next := clips[i-1], clips[i]
		// A color clip has no file, and its color may match the picture it cuts to.
		if prev.File == "" || next.File == "" || prev.File == next.File || prev.End() != next.Start || covered(tl, next.Start) ||
			changed(prev) || changed(next) {
			continue
		}
		start, shown := programJoin(tl, next.Start)
		if !shown {
			continue // an op cut it away
		}
		at := float64(start) * frame
		seen := false
		for _, cut := range m.Cuts {
			seen = seen || math.Abs(cut-at) <= lengthFrames*frame+1e-6
		}
		if !seen {
			found = true
			r.add(CheckCuts, StatusWarn, "no cut seen at %.2fs, where clip %s starts", at, next.Name())
		}
	}
	if !found {
		r.add(CheckCuts, StatusPass, "a cut is seen at every change of media that was checked")
	}
}

func covered(tl *project.Timeline, frame int) bool {
	for _, t := range tl.Tracks[1:] {
		for _, c := range t.Clips {
			if t.Kind == project.KindVideo && c.Kind != project.ClipImage && frame >= c.Start && frame <= c.End() {
				return true
			}
		}
	}
	return false
}

// changed reports whether effects alter how the clip looks.
func changed(c *project.PlacedClip) bool {
	return c.Transformed() || len(c.Opacity) > 0 || c.FadeIn > 0 || c.FadeOut > 0 || c.Key != nil || c.ShapeMask != nil
}

// unfaded trims s to the part of clip c that is outside its fades.
func unfaded(tl *project.Timeline, c *project.PlacedClip, s Span) Span {
	fps := float64(tl.FPS)
	return Span{From: max(s.From, float64(c.Start+c.FadeIn)/fps), To: min(s.To, float64(c.End()-c.FadeOut)/fps)}
}

// quietest returns the lowest level, in dB, that the clip's volume gives between two timeline times.
func quietest(tl *project.Timeline, c *project.PlacedClip, from, to float64) float64 {
	if len(c.Volume) == 0 {
		return 0
	}
	first, last := from*float64(tl.FPS)-float64(c.Start), to*float64(tl.FPS)-float64(c.Start)
	low := math.Min(c.Volume.At(first), c.Volume.At(last))
	for _, k := range c.Volume {
		if f := float64(k.Frame); f > first && f < last {
			low = min(low, k.Value)
		}
	}
	return low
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
	out, err := ffmpeg.CombinedOutput(cmd)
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

// baseSpan is a measured span moved to the times of the composed base, where the clips are. Adding shift takes it
// back to the times of the render.
type baseSpan struct {
	Span
	shift float64
}

// inBase moves each span of the render to the base. A span that runs across a cut becomes several parts, which are
// still one stretch of the render.
func inBase(tl *project.Timeline, spans []Span) [][]baseSpan {
	fps := float64(tl.FPS)
	out := make([][]baseSpan, len(spans))
	for _, g := range tl.Segments() {
		at, shift := float64(g.At)/fps, float64(g.At-g.From)/fps
		end := at + float64(g.To-g.From)/fps
		for i, s := range spans {
			if from, to := max(s.From, at), min(s.To, end); to > from {
				out[i] = append(out[i], baseSpan{Span: Span{From: from - shift, To: to - shift}, shift: shift})
			}
		}
	}
	return out
}

// under returns the parts that fall under clip c outside its fades.
func under(tl *project.Timeline, c *project.PlacedClip, parts []baseSpan) []baseSpan {
	var out []baseSpan
	for _, s := range parts {
		if from, to := overlap(tl, c, unfaded(tl, c, s.Span)); to > from {
			out = append(out, baseSpan{Span: Span{From: from, To: to}, shift: s.shift})
		}
	}
	return out
}

func length(parts []baseSpan) float64 {
	total := 0.0
	for _, s := range parts {
		total += s.To - s.From
	}
	return total
}

// extent returns the first and last time of the parts in the render. parts must not be empty.
func extent(parts []baseSpan) (float64, float64) {
	return parts[0].From + parts[0].shift, parts[len(parts)-1].To + parts[len(parts)-1].shift
}

// programJoin returns the program frame where the base frames before and from frame n both still play.
func programJoin(tl *project.Timeline, n int) (int, bool) {
	for _, g := range tl.Segments() {
		if n > g.From && n < g.To {
			return g.At + n - g.From, true
		}
	}
	return 0, false
}

// TruePeakLimit is the true peak in dBTP that a render with output.limiter may not pass.
const TruePeakLimit = -1.5

// LoudnessTolerance is how far in LU the mix of a render may be from output.loudness.
const LoudnessTolerance = 1.0

// checkLoudness compares the integrated loudness of the render with output.loudness, when the project sets it.
func (r *Report) checkLoudness(tl *project.Timeline, m *Measurement) {
	if tl.Output.Limiter && m.Loudness != nil {
		r.expect(m.Loudness.TruePeak <= TruePeakLimit, CheckTruePeak, "true peak is %.1f dBTP; output.limiter holds it under %g",
			m.Loudness.TruePeak, TruePeakLimit)
	}
	if tl.Output.Loudness == nil {
		return
	}
	want := *tl.Output.Loudness
	if m.Loudness == nil || m.Loudness.Integrated <= -70 {
		r.add(CheckLoudness, StatusWarn, "the render has no sound to measure; output.loudness is %g LUFS", want)
		return
	}
	r.expect(math.Abs(m.Loudness.Integrated-want) <= LoudnessTolerance, CheckLoudness,
		"integrated loudness is %.1f LUFS; output.loudness is %g, within %g LU", m.Loudness.Integrated, want, LoudnessTolerance)
}

// checkProfile compares the file's pixel format, profile name and, in a .mov file, video tag with the profile the
// project asked for. The compiler writes them from the same table row. ffprobe names no profile for some codecs
// (FFV1), and a Matroska file has no tag a probe can read, so those are compared as absent. A file whose probe has no
// pixel format was not measured.
func (r *Report) checkProfile(tl *project.Timeline, m *Measurement, vc *project.VideoCodec, p *project.VideoProfile) {
	if m.PixFmt == "" {
		r.add(CheckProfile, StatusPass, "not measured: ffprobe reported no pixel format")
		return
	}
	got := fmt.Sprintf("%s, profile name %q", m.PixFmt, m.Profile)
	want := fmt.Sprintf("%s, profile name %q", p.ProbePixFmt, p.ProbeProfile)
	ok := m.PixFmt == p.ProbePixFmt && m.Profile == p.ProbeProfile
	if tl.Output.Container == "mov" && p.Tag != "" {
		got += fmt.Sprintf(", tag %q", m.VideoTag)
		want += fmt.Sprintf(", tag %q", p.Tag)
		ok = ok && m.VideoTag == p.Tag
	}
	r.expect(ok, CheckProfile, "file is %s; %s %s writes %s", got, vc.Name, p.Name, want)
}
