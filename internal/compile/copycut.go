package compile

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// CopySkew is the most seconds the first sound of a source may start from the first picture before a copy cut refuses
// it: the cut copies both streams from one time, so a larger gap would show as a gap in sync.
const CopySkew = 0.05

// CopyOutputs lists the output extensions a copy writes. A copy into Matroska measured with its sound starting 80 ms before
// its picture and ending later than the span, so only MP4 is written.
var CopyOutputs = []string{"mp4"}

// CopyCode names why a copy cut is refused. Each is a code of a diagnostic.
type CopyCode string

// The refusals of a copy cut, in the order CopyCut tests them.
const (
	CopyTracks    CopyCode = "copy_tracks"
	CopyEffects   CopyCode = "copy_effects"
	CopyRetime    CopyCode = "copy_retime"
	CopyOutput    CopyCode = "copy_output"
	CopySource    CopyCode = "copy_source"
	CopyContainer CopyCode = "copy_container"
	CopyRender    CopyCode = "copy_render"
	CopyKeyframes CopyCode = "copy_keyframes"
)

// CopyRefusalInfo describes one refusal for the error message and `dalcy guide`.
type CopyRefusalInfo struct {
	Code CopyCode
	// Reason says what the project has that a copy cannot keep; Fix says what to change.
	Reason, Fix string
}

// CopyRefusals lists every refusal. CopyCut, the render's flag check and the guide read this table.
var CopyRefusals = []CopyRefusalInfo{
	{CopyTracks, "the project has more than one clip, a clip placed after a gap, or a track other than one video track with one clip",
		"copy one clip, or render normally to join clips"},
	{CopyEffects, "the clip or project has an effect, fade, volume, transition, caption, op or track setting that changes the picture or sound",
		"remove it, or render normally"},
	{CopyRetime, "the clip has a `speed`", "remove `speed`, or render normally"},
	{CopyOutput, "an encoding setting is written, or `size`, `fps` or `audio_rate` differs from the source's",
		"remove the encoding setting, or set size, fps and audio_rate to the source's"},
	{CopySource, fmt.Sprintf("the source is not a constant-rate video file in an MP4 or MOV container, or its sound starts more than %g seconds from its picture (measured: Matroska sources are not cut, since a copy from Matroska into Matroska did not stop at its end)", CopySkew),
		"render normally"},
	{CopyContainer, fmt.Sprintf("the output file is not one of %s, or its container does not hold the source's video or sound codec (measured: a copy into Matroska started its sound 80 ms before its picture)", strings.Join(CopyOutputs, ", ")),
		"name an .mp4 output file, and use a source whose codecs MP4 holds"},
	{CopyRender, "the render was asked for a range, a draft, chunks or a report", "run a plain `dalcy render`"},
	{CopyKeyframes, fmt.Sprintf("the keyframe at or before `in` cannot be found within %d packets", ffmpeg.MaxScanPackets),
		"cut a source that has closer keyframes, or render normally"},
}

// CopyRefusal is a refused copy cut.
type CopyRefusal struct {
	Code CopyCode
	// Detail names the project's value that caused it.
	Detail string
}

func (r *CopyRefusal) Error() string {
	for _, info := range CopyRefusals {
		if info.Code == r.Code {
			return fmt.Sprintf("output.copy cannot copy this project (%s): %s; %s", r.Code, r.Detail, info.Fix)
		}
	}
	return string(r.Code) + ": " + r.Detail
}

// KeyScanner finds the keyframes of a file. *ffmpeg.Prober implements it.
type KeyScanner interface {
	ScanKeys(ctx context.Context, path string, at float64) (*ffmpeg.KeyScan, error)
}

// CopyPlan is a copy cut that CopyCut accepted.
type CopyPlan struct {
	// Args are the ffmpeg arguments without the program name, relative to the project directory. Output is the file.
	Args   []string
	Output string
	// File is the source, relative to the project directory.
	File string
	// In and Out are the clip's source frames as written (Out is not included); Start is the keyframe at or before In,
	// where the copy begins. All are counted from the source's first picture.
	In, Out, Start int
	// Delay is the number of pictures the source's decoder holds back. A copy ends at a packet time in decoding order,
	// so it keeps up to Delay pictures after Out.
	Delay int
	// Path is the source as the project directory reaches it, and Seek the -ss time in seconds of the source's clock.
	Path string
	Seek float64
	// Audio is set when the sound is copied too.
	Audio bool
	// Source describes the source's picture stream, which the copy keeps unchanged.
	Source *ffmpeg.KeyScan
}

// Lead is how many pictures the copy shows before In.
func (p *CopyPlan) Lead() int { return p.In - p.Start }

// Frames is the number of pictures from Start up to Out; the copy holds Frames to Frames+Delay pictures.
func (p *CopyPlan) Frames() int { return p.Out - p.Start }

// CopyCut decides whether tl can be rendered by copying the source's streams, and if so says how. It is the one place
// that decides: the render, `dalcy check`, the verify check and the guide all read its answer. A refusal is the
// reason; the error is for a source that could not be read. tl, ctx and scan must not be nil.
func CopyCut(ctx context.Context, tl *project.Timeline, scan KeyScanner) (*CopyPlan, *CopyRefusal, error) {
	c, why := copyClip(tl)
	if why != nil {
		return nil, why, nil
	}
	v := c.Info.Video
	fps := float64(tl.FPS)
	at := v.StartTime + float64(c.In)/fps
	file := c.File
	if !filepath.IsAbs(file) {
		file = filepath.Join(tl.Dir, file)
	}
	ks, err := scan.ScanKeys(ctx, file, at)
	if errors.Is(err, ffmpeg.ErrScanTooLong) {
		return nil, &CopyRefusal{CopyKeyframes, fmt.Sprintf("more than %d packets lie between the keyframe before frame %d and the frame", ffmpeg.MaxScanPackets, c.In)}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	start, found := -1, false
	for _, k := range ks.Keys {
		// One rounding rule for every keyframe time: to the nearest source frame.
		if f := int(math.Round((k - v.StartTime) * fps)); f <= c.In && f >= 0 && f > start {
			start, found = f, true
		}
	}
	if !found {
		return nil, &CopyRefusal{CopyKeyframes, fmt.Sprintf("no keyframe is at or before frame %d", c.In)}, nil
	}
	p := &CopyPlan{Path: file, File: c.File, In: c.In, Out: c.Out, Start: start, Delay: ks.Delay, Audio: c.Audio, Source: ks}
	p.Output = FileArg(tl.Output.File)
	// -ss is an absolute time (-seek_timestamp 1; without it ffmpeg adds the file's start time) and the keyframe's time rounded up to a microsecond, so the seek never lands on the keyframe before it; -t
	// stops half a picture early, so the picture that starts at the end is not kept for want of a rounding.
	ss := math.Ceil((v.StartTime+float64(start)/fps)*1e6) / 1e6
	p.Seek = ss
	p.Args = []string{"-hide_banner", "-nostdin", "-y", "-seek_timestamp", "1", "-ss", strconv.FormatFloat(ss, 'f', 6, 64), "-i", FileArg(c.File),
		"-t", strconv.FormatFloat((float64(p.Frames())-0.5)/fps, 'f', 6, 64), "-map", "0:v:0"}
	if c.Audio {
		p.Args = append(p.Args, "-map", "0:a:0")
	} else {
		p.Args = append(p.Args, "-an")
	}
	p.Args = append(p.Args, "-map_chapters", "-1", "-c", "copy")
	vc, _ := copyVideoCodec(v.Codec)
	if cont, _ := project.LookupContainer(tl.Output.Container); vc.MP4Tag != "" && cont.Ext == "mp4" {
		p.Args = append(p.Args, "-tag:v", vc.MP4Tag)
	}
	if cont, _ := project.LookupContainer(tl.Output.Container); cont.FastStart {
		p.Args = append(p.Args, "-movflags", "+faststart")
	}
	p.Args = append(p.Args, "-progress", "pipe:1", "-nostats", p.Output)
	return p, nil, nil
}

// copyVideoCodec returns the project codec whose ffprobe name is name.
func copyVideoCodec(name string) (*project.VideoCodec, bool) {
	i := slices.IndexFunc(project.VideoCodecs, func(c project.VideoCodec) bool { return c.ProbeName == name })
	if i < 0 {
		return nil, false
	}
	return &project.VideoCodecs[i], true
}

// copyClip returns the one clip a copy cut copies, or the refusal that does not need the source's keyframes.
func copyClip(tl *project.Timeline) (*project.PlacedClip, *CopyRefusal) {
	if len(tl.Tracks) != 1 || tl.Tracks[0].Kind != project.KindVideo || len(tl.Tracks[0].Clips) != 1 {
		return nil, &CopyRefusal{CopyTracks, fmt.Sprintf("it has %d tracks and %d clips", len(tl.Tracks), len(tl.Clips()))}
	}
	t, c := tl.Tracks[0], tl.Tracks[0].Clips[0]
	switch {
	case c.Start != 0:
		return nil, &CopyRefusal{CopyTracks, fmt.Sprintf("clip %s starts at frame %d, after a gap that a copy would drop", c.Name(), c.Start)}
	case c.Kind != project.ClipMedia:
		return nil, &CopyRefusal{CopyTracks, fmt.Sprintf("clip %s is a %s clip, not a video file", c.Name(), c.Kind)}
	case !c.None() || len(c.Volume) > 0 || c.Transition != "":
		return nil, &CopyRefusal{CopyEffects, fmt.Sprintf("clip %s has an effect, volume or transition", c.Name())}
	case len(tl.Steps) > 0 || tl.Captions != nil || t.Duck != nil || t.Compress != nil || t.Blend != "":
		return nil, &CopyRefusal{CopyEffects, "the project has ops, captions or a track setting"}
	case c.Retime != nil:
		return nil, &CopyRefusal{CopyRetime, fmt.Sprintf("clip %s has a speed", c.Name())}
	}
	v, a := c.Info.Video, c.Info.Audio
	switch {
	case len(tl.Output.CopyEncoding) > 0:
		return nil, &CopyRefusal{CopyOutput, strings.Join(tl.Output.CopyEncoding, ", ") + " is written"}
	case v == nil:
		return nil, &CopyRefusal{CopySource, "the file has no picture"}
	case !strings.Contains(c.Info.Format, "mov"):
		// In the measured FFmpeg a cut of a Matroska source into Matroska did not stop at its end, so only MP4 and MOV sources are cut.
		return nil, &CopyRefusal{CopySource, fmt.Sprintf("the file is %q, not an MP4 or MOV file; only MP4 and MOV sources are cut (measured: a copy from Matroska into Matroska did not stop at its end)", c.Info.Format)}
	case !v.ConstantRate:
		return nil, &CopyRefusal{CopySource, "the picture's frame rate varies"}
	case v.Width != tl.Width || v.Height != tl.Height:
		return nil, &CopyRefusal{CopyOutput, fmt.Sprintf("the source is %dx%d and output.size is %dx%d", v.Width, v.Height, tl.Width, tl.Height)}
	case int64(v.RateNum) != int64(tl.FPS)*int64(v.RateDen):
		return nil, &CopyRefusal{CopyOutput, fmt.Sprintf("the source runs at %g fps and output.fps is %d", v.FrameRate(), tl.FPS)}
	case c.Audio && a.SampleRate != tl.AudioRate:
		return nil, &CopyRefusal{CopyOutput, fmt.Sprintf("the source's sound is %d Hz and output.audio_rate is %d", a.SampleRate, tl.AudioRate)}
	case c.Audio && math.Abs(a.StartTime-c.Info.Video.StartTime) > CopySkew:
		return nil, &CopyRefusal{CopySource, fmt.Sprintf("the sound starts %.3fs from the picture", a.StartTime-v.StartTime)}
	}
	vc, ok := copyVideoCodec(v.Codec)
	cont, known := project.LookupContainer(tl.Output.Container)
	switch {
	case !known || !slices.Contains(CopyOutputs, cont.Ext):
		return nil, &CopyRefusal{CopyContainer, fmt.Sprintf("output file %q is not an .%s file (measured: a copy into Matroska started its sound 80 ms before its picture)", tl.Output.File, strings.Join(CopyOutputs, " or ."))}
	case !ok || !slices.Contains(cont.Video, vc.Name):
		return nil, &CopyRefusal{CopyContainer, fmt.Sprintf(".%s does not hold %s video", cont.Ext, v.Codec)}
	}
	if c.Audio {
		ac := slices.IndexFunc(project.AudioCodecs, func(x project.AudioCodec) bool { return x.ProbeName == a.Codec })
		if ac < 0 || !slices.Contains(cont.Audio, project.AudioCodecs[ac].Name) {
			return nil, &CopyRefusal{CopyContainer, fmt.Sprintf(".%s does not hold %s sound", cont.Ext, a.Codec)}
		}
	}
	return c, nil
}

// CopySweep is what the sweep of TestCopyCutSweep measured, which the guide states and the test holds the copy to.
// The sweep cuts each fixture at 11 start frames across a keyframe gap and across keyframes, each cut 3 and 60 frames
// long, and the largest value seen of each figure is here. Other sources can differ.
var CopySweep = struct {
	// Fixtures describes the sources, and Cuts how many cuts were made.
	Fixtures string
	Cuts     int
	// MaxLead is the most pictures a copy showed before `in`, which is the keyframe gap less one.
	MaxLead int
	// MaxTail is the most pictures past `out` that a copy kept, and MaxSkewMS the largest start difference between
	// the copy's sound and picture in milliseconds.
	MaxTail int
	// MaxReach is how far past `out`, in pictures, the furthest kept picture lay: the pictures kept after `out` are the
	// ones decoded before the cut's end, not always the next ones.
	MaxReach  int
	MaxSkewMS float64
}{
	Fixtures: "h264 with B-frames, MP4; h264 without B-frames, MP4; h265 with B-frames, MP4",
	Cuts:     66, MaxLead: 47, MaxTail: 2, MaxReach: 5, MaxSkewMS: 0,
}

// CopyMeasured states the measured figures of CopySweep for the guide.
func CopyMeasured() string {
	s := CopySweep
	return fmt.Sprintf("Measured on %s over %d cuts: the copy began at most %d pictures before `in`, kept at most %d pictures after "+
		"`out`, the furthest %d pictures past it, and its sound started at most %g ms (to the nearest millisecond) from its picture. The sweep fails above these figures, and another source can differ.",
		s.Fixtures, s.Cuts, s.MaxLead, s.MaxTail, s.MaxReach, s.MaxSkewMS)
}
