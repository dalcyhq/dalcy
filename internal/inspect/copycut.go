package inspect

import (
	"context"
	"fmt"
	"math"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// copyProblem says when the copy_cut check fails, for the guide.
func copyProblem() string {
	return fmt.Sprintf("a render of a project with `output.copy` is not what CopyCut says it keeps: the picture stream's codec, "+
		"profile, level, pixel format or size differs from the source's, the first picture is not a keyframe, or the sound starts "+
		"more than %g s from the picture. A copy render also reports frame_count (the span's frames up to the span plus the "+
		"source's picture delay), audio_length (within %g frame plus %g ms of the span), format, container and codec_tag "+
		"against the copy's span and the source's codecs, and no other check runs",
		compile.CopySkew, lengthFrames, aacFrame*1000)
}

// verifyCopy checks a render made by `output.copy` against the plan that CopyCut makes for the project. It reads the
// plan from the same function the render used, so the span, the source's codecs and the picture delay are the render's
// own. It returns an error only when ffprobe cannot read the render.
func (r *Report) verifyCopy(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, file string, m *Measurement) error {
	prober := ffmpeg.NewProber(tools, "")
	plan, refusal, err := compile.CopyCut(ctx, tl, prober)
	if err != nil {
		return err
	}
	if refusal != nil {
		r.add(CheckCopyCut, StatusFail, "%s", refusal.Error())
		return nil
	}
	info, err := prober.Probe(ctx, file)
	if err != nil {
		return err
	}
	out, err := prober.ScanKeys(ctx, file, 0)
	if err != nil {
		return err
	}
	frame := 1 / float64(tl.FPS)
	lo, hi := plan.Frames(), plan.Frames()+plan.Delay
	r.expect(m.Frames >= lo && m.Frames <= hi, CheckFrameCount,
		"%d frames; the copy holds %d to %d (%d from the keyframe at frame %d to frame %d, plus up to %d the source delays)",
		m.Frames, lo, hi, plan.Frames(), plan.Start, plan.Out, plan.Delay)
	src := plan.Source
	if plan.Audio {
		want := float64(plan.Frames()) * frame
		r.expect(math.Abs(m.AudioDuration-want) <= lengthFrames*frame+aacFrame, CheckAudioLength,
			"sound is %.3fs; the copy's span is %.3fs", m.AudioDuration, want)
	}
	audio, rate := "", 0
	if plan.Audio {
		audio, rate = tl.Tracks[0].Clips[0].Info.Audio.Codec, tl.AudioRate
	}
	got := fmt.Sprintf("%s %g fps %s %s %d Hz", m.Size, m.FPS, m.VideoCodec, m.AudioCodec, m.SampleRate)
	want := fmt.Sprintf("%dx%d %d fps %s %s %d Hz", tl.Width, tl.Height, tl.FPS, src.Codec, audio, rate)
	r.expect(got == want, CheckFormat, "file is %s; the source is %s", got, want)
	if c, ok := project.LookupContainer(tl.Output.Container); ok {
		r.expect(m.Container == c.Formats, CheckContainer, "file is %q; .%s should be %q", m.Container, c.Ext, c.Formats)
		if tag := copyTag(src.Codec); tag != "" && c.Ext == "mp4" {
			status := StatusPass
			if m.VideoTag != tag {
				status = StatusWarn
			}
			r.add(CheckCodecTag, status, "video tag is %q; %s in MP4 needs %q to play in QuickTime and Safari", m.VideoTag, src.Codec, tag)
		}
	}

	same := out.Codec == src.Codec && out.Profile == src.Profile && out.Level == src.Level && out.PixFmt == src.PixFmt &&
		out.Width == src.Width && out.Height == src.Height
	skew := 0.0
	if plan.Audio && info.Audio != nil && info.Video != nil {
		skew = info.Audio.StartTime - info.Video.StartTime
	}
	r.expect(same && out.FirstIsKey && math.Abs(skew) <= compile.CopySkew, CheckCopyCut,
		"picture %s %s level %d %s %dx%d (source %s %s level %d %s %dx%d), first picture is a keyframe: %t, sound starts %.3fs from the picture, copied from frame %d to %d",
		out.Codec, out.Profile, out.Level, out.PixFmt, out.Width, out.Height, src.Codec, src.Profile, src.Level, src.PixFmt,
		src.Width, src.Height, out.FirstIsKey, skew, plan.Start, plan.Out)
	return nil
}

// copyTag returns the MP4 tag that the project codec with ffprobe name codec needs, or empty.
func copyTag(codec string) string {
	for _, c := range project.VideoCodecs {
		if c.ProbeName == codec {
			return c.MP4Tag
		}
	}
	return ""
}
