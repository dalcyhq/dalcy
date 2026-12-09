package project

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

// WarnClips is the clip count above which a project gets a warning. A render opens one input per clip: at
// 1920x1080 it takes about 1.1 GB plus 40 MB per clip.
const WarnClips = 50

// Prober describes media files. *ffmpeg.Prober implements it.
type Prober interface {
	Probe(ctx context.Context, path string) (*ffmpeg.MediaInfo, error)
}

// Timeline is a validated project with every time resolved to a frame number at FPS and every clip placed.
type Timeline struct {
	// File is the project file path as given to Load, and Dir the directory media paths are relative to.
	File string
	Dir  string

	FPS       int
	Width     int
	Height    int
	AudioRate int
	Output    ResolvedOutput
	Tracks    []*PlacedTrack
}

// ResolvedOutput holds the output settings with defaults filled in. File is relative to Timeline.Dir unless
// absolute.
type ResolvedOutput struct {
	File         string
	VideoCodec   string
	CRF          int
	Preset       string
	AudioCodec   string
	AudioBitrate string
}

// PlacedTrack is a track whose clips have timeline positions, in timeline order.
type PlacedTrack struct {
	Name  string
	Kind  string
	Clips []*PlacedClip
}

// PlacedClip is a media clip with its source range and timeline position in frames at Timeline.FPS.
type PlacedClip struct {
	ID string
	// Path locates the clip in the project file, such as `tracks[0].clips[1]`.
	Path  string
	Media string
	// File is the media path relative to Timeline.Dir unless absolute.
	File string
	Info *ffmpeg.MediaInfo
	// In and Out are source frames after converting the source to Timeline.FPS; Out is not included.
	In, Out int
	// Start is the first timeline frame.
	Start int
	// Audio reports whether the clip plays the sound of its media.
	Audio bool
}

// Length returns the clip length in frames.
func (c *PlacedClip) Length() int { return c.Out - c.In }

// End returns the timeline frame after the clip's last frame.
func (c *PlacedClip) End() int { return c.Start + c.Length() }

// Frames returns the exclusive end frame of the composed picture.
func (tl *Timeline) Frames() int {
	end := 0
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			end = max(end, c.End())
		}
	}
	return end
}

// Clips returns every placed clip, track by track.
func (tl *Timeline) Clips() []*PlacedClip {
	var out []*PlacedClip
	for _, t := range tl.Tracks {
		out = append(out, t.Clips...)
	}
	return out
}

// Load reads the project file at path, validates it, probes its media and places its clips. It returns an error
// only when the file cannot be read; problems in the project are returned as diagnostics, and the timeline is nil
// when any of them is an error. prober must not be nil.
func Load(ctx context.Context, path string, prober Prober) (*Timeline, []Diagnostic, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	f, src, ds := decode(path, data)
	if f == nil {
		return nil, ds, nil
	}
	r := &resolver{ctx: ctx, prober: prober, file: f, d: &diag{src: src}, dir: filepath.Dir(path),
		media: map[string]*ffmpeg.MediaInfo{}}
	tl := r.resolve(path)
	if HasErrors(r.d.out) {
		return nil, r.d.out, nil
	}
	return tl, r.d.out, nil
}

type resolver struct {
	ctx    context.Context
	prober Prober
	file   *File
	d      *diag
	dir    string
	media  map[string]*ffmpeg.MediaInfo
}

var sizeRe = regexp.MustCompile(`^(\d+)x(\d+)$`)

var bitrateRe = regexp.MustCompile(`^\d+[kM]?$`)

func (r *resolver) resolve(path string) *Timeline {
	f := r.file
	root := fieldPath{}
	tl := &Timeline{File: path, Dir: r.dir}

	if f.Dalcy != FormatVersion {
		if f.Dalcy == 0 {
			r.d.errorf(CodeVersion, root.child("dalcy"), "missing file format version; add `dalcy: %d`", FormatVersion)
		} else {
			r.d.errorf(CodeVersion, root.child("dalcy"), "file format version %d is not supported; this dalcy reads version %d", f.Dalcy, FormatVersion)
		}
	}
	r.resolveOutput(tl)
	r.resolveTracks(tl)
	r.checkOutputFile(tl)
	return tl
}

func (r *resolver) resolveOutput(tl *Timeline) {
	o := r.file.Output
	op := fieldPath{"output"}

	if o.File == "" {
		r.d.errorf(CodeRequired, op.child("file"), "output file is required")
	}
	tl.Output.File = o.File

	switch m := sizeRe.FindStringSubmatch(o.Size); {
	case o.Size == "":
		r.d.errorf(CodeRequired, op.child("size"), "output size is required, such as 1920x1080")
	case m == nil:
		r.d.errorf(CodeInvalid, op.child("size"), "invalid size %q; write WIDTHxHEIGHT, such as 1920x1080", o.Size)
	default:
		tl.Width, _ = strconv.Atoi(m[1])
		tl.Height, _ = strconv.Atoi(m[2])
		if tl.Width <= 0 || tl.Height <= 0 || tl.Width%2 != 0 || tl.Height%2 != 0 {
			r.d.errorf(CodeInvalid, op.child("size"), "size %q must have positive, even width and height", o.Size)
		}
	}

	switch {
	case o.FPS == 0:
		r.d.errorf(CodeRequired, op.child("fps"), "output fps is required, such as 24")
	case o.FPS < 0 || o.FPS > 240:
		r.d.errorf(CodeInvalid, op.child("fps"), "fps %d is outside 1-240", o.FPS)
	}
	tl.FPS = o.FPS

	tl.AudioRate = o.AudioRate
	switch {
	case tl.AudioRate == 0:
		tl.AudioRate = 48000
	case tl.AudioRate < 8000 || tl.AudioRate > 192000:
		r.d.errorf(CodeInvalid, op.child("audio_rate"), "audio rate %d is outside 8000-192000", tl.AudioRate)
	}

	vp := op.child("video")
	switch o.Video.Codec {
	case "", "h264":
		tl.Output.VideoCodec = "h264"
	default:
		r.d.errorf(CodeUnsupported, vp.child("codec"), "video codec %q is not supported; use h264", o.Video.Codec)
	}
	tl.Output.CRF = 18
	if o.Video.CRF != nil {
		tl.Output.CRF = *o.Video.CRF
		if tl.Output.CRF < 0 || tl.Output.CRF > 51 {
			r.d.errorf(CodeInvalid, vp.child("crf"), "crf %d is outside 0-51", tl.Output.CRF)
		}
	}
	tl.Output.Preset = "medium"
	if o.Video.Preset != "" {
		if !validPreset(o.Video.Preset) {
			r.d.errorf(CodeInvalid, vp.child("preset"), "unknown x264 preset %q", o.Video.Preset)
		}
		tl.Output.Preset = o.Video.Preset
	}

	ap := op.child("audio")
	switch o.Audio.Codec {
	case "", "aac":
		tl.Output.AudioCodec = "aac"
	default:
		r.d.errorf(CodeUnsupported, ap.child("codec"), "audio codec %q is not supported; use aac", o.Audio.Codec)
	}
	tl.Output.AudioBitrate = "192k"
	if o.Audio.Bitrate != "" {
		if !bitrateRe.MatchString(o.Audio.Bitrate) {
			r.d.errorf(CodeInvalid, ap.child("bitrate"), "invalid bitrate %q, such as 192k", o.Audio.Bitrate)
		}
		tl.Output.AudioBitrate = o.Audio.Bitrate
	}
}

func validPreset(p string) bool {
	switch p {
	case "ultrafast", "superfast", "veryfast", "faster", "fast", "medium", "slow", "slower", "veryslow", "placebo":
		return true
	}
	return false
}

func (r *resolver) resolveTracks(tl *Timeline) {
	tracks := r.file.Tracks
	tp := fieldPath{"tracks"}
	if len(tracks) == 0 {
		r.d.errorf(CodeEmptyTimeline, tp, "the project has no tracks; add a video track with clips")
		return
	}
	for i, t := range tracks {
		p := tp.index(i)
		if i > 0 {
			r.d.errorf(CodeUnsupported, p, "only one track is supported in this version")
			continue
		}
		switch t.Kind {
		case "video":
		case "":
			r.d.errorf(CodeRequired, p.child("kind"), "track kind is required; the first track is `kind: video`")
			continue
		default:
			r.d.errorf(CodeUnsupported, p.child("kind"), "track kind %q is not supported; the first track is `kind: video`", t.Kind)
			continue
		}
		tl.Tracks = append(tl.Tracks, r.placeTrack(tl, p, t))
	}
}

func (r *resolver) placeTrack(tl *Timeline, tp fieldPath, t Track) *PlacedTrack {
	pt := &PlacedTrack{Name: t.Name, Kind: t.Kind}
	if len(t.Clips) == 0 {
		r.d.errorf(CodeEmptyTimeline, tp.child("clips"), "the track has no clips")
		return pt
	}
	if len(t.Clips) > WarnClips {
		r.d.warnf(CodeClipCount, tp.child("clips"), "%d clips; above %d a render may need more than 3 GB of memory at 1920x1080",
			len(t.Clips), WarnClips)
	}
	ids := map[string]fieldPath{}
	end := 0
	for i, c := range t.Clips {
		p := tp.child("clips").index(i)
		if c.ID != "" {
			if prev, ok := ids[c.ID]; ok {
				r.d.errorf(CodeDuplicateID, p.child("id"), "clip id %q is already used at %s", c.ID, prev)
			} else {
				ids[c.ID] = p
			}
		}
		pc := r.placeClip(tl, p, c, end)
		if pc == nil {
			continue
		}
		pt.Clips = append(pt.Clips, pc)
		end = pc.End()
	}
	return pt
}

// placeClip resolves one clip. prevEnd is the end frame of the previous clip on the track. It returns nil when
// the clip has errors that prevent placing it.
func (r *resolver) placeClip(tl *Timeline, p fieldPath, c Clip, prevEnd int) *PlacedClip {
	pc := &PlacedClip{ID: c.ID, Path: p.String(), Media: c.Media}
	ok := true

	switch c.Media {
	case "":
		r.d.errorf(CodeRequired, p.child("media"), "media is required")
		ok = false
	default:
		info, file := r.probeMedia(c.Media, p.child("media"))
		if info == nil {
			ok = false
		}
		pc.Info, pc.File = info, file
	}

	in, inOK := r.frame(tl, p.child("in"), c.In, true)
	out, outOK := r.frame(tl, p.child("out"), c.Out, true)
	if !inOK || !outOK || tl.FPS <= 0 {
		return nil
	}
	pc.In, pc.Out = in, out
	if in >= out {
		r.d.errorf(CodeRange, p.child("out"), "out (%s, frame %d) must be after in (%s, frame %d)", c.Out, out, c.In, in)
		ok = false
	}
	if pc.Info != nil && pc.Info.Video != nil {
		avail := pc.Info.Video.FramesAt(tl.FPS)
		if out > avail {
			r.d.errorf(CodeRange, p.child("out"), "out (%s, frame %d) is past the end of %s (%d frames at %d fps)",
				c.Out, out, c.Media, avail, tl.FPS)
			ok = false
		}
	}

	pc.Start = prevEnd
	if c.At != "" {
		at, atOK := r.frame(tl, p.child("at"), c.At, true)
		if !atOK {
			return nil
		}
		switch {
		case at < prevEnd:
			r.d.errorf(CodeOverlap, p.child("at"), "the clip starts at frame %d, before the previous clip ends at frame %d", at, prevEnd)
			ok = false
		case at > prevEnd:
			r.d.errorf(CodeUnsupported, p.child("at"), "a gap before this clip (frames %d-%d) is not supported in this version; remove `at` or set it to %df", prevEnd, at, prevEnd)
			ok = false
		}
		pc.Start = at
	}

	pc.Audio = pc.Info != nil && pc.Info.Audio != nil && (c.Audio == nil || *c.Audio)
	if !ok {
		return nil
	}
	return pc
}

// frame parses a time at p and converts it to a frame number, warning when it falls between frames.
func (r *resolver) frame(tl *Timeline, p fieldPath, text string, required bool) (int, bool) {
	if text == "" {
		if required {
			r.d.errorf(CodeRequired, p, "a time is required, such as 2.5s or 60f")
		}
		return 0, false
	}
	t, err := ParseTime(text)
	if err != nil {
		r.d.errorf(CodeTime, p, "%s", err)
		return 0, false
	}
	if tl.FPS <= 0 {
		return 0, false
	}
	n, onGrid := t.Frame(tl.FPS)
	if n > 1<<30 {
		r.d.errorf(CodeTime, p, "time %s is too large", text)
		return 0, false
	}
	if !onGrid {
		r.d.warnf(CodeOffGrid, p, "%s falls between frames at %d fps; using frame %d (%s)", text, tl.FPS, n, frameSeconds(int(n), tl.FPS))
	}
	return int(n), true
}

func frameSeconds(n, fps int) string {
	return strconv.FormatFloat(float64(n)/float64(fps), 'f', -1, 64) + "s"
}

// probeMedia returns the description and path of a media entry, probing each entry once.
func (r *resolver) probeMedia(name string, p fieldPath) (*ffmpeg.MediaInfo, string) {
	rel, ok := r.file.Media[name]
	if !ok {
		r.d.errorf(CodeUnknownMedia, p, "media %q is not listed under `media`", name)
		return nil, ""
	}
	if info, ok := r.media[name]; ok {
		return info, rel
	}
	mp := fieldPath{"media", name}
	file := rel
	if !filepath.IsAbs(file) {
		file = filepath.Join(r.dir, file)
	}
	info, err := r.prober.Probe(r.ctx, file)
	switch {
	case errors.Is(err, os.ErrNotExist):
		r.d.errorf(CodeMediaFile, mp, "media file %s does not exist", file)
	case err != nil:
		r.d.errorf(CodeMediaFile, mp, "cannot read media file %s: %s", file, err)
	case info.Video == nil:
		r.d.errorf(CodeNoVideo, mp, "media file %s has no video stream", file)
		info = nil
	case info.Video.Seconds() <= 0:
		r.d.errorf(CodeUnknownLength, mp, "media file %s does not record how long its picture is; copy it into an MP4 file (ffmpeg -i IN -c copy OUT.mp4)", file)
		info = nil
	}
	if err != nil {
		info = nil
	}
	r.media[name] = info
	return info, filepath.Clean(rel)
}

// checkOutputFile refuses an output path that names one of the media files, which a render would overwrite.
func (r *resolver) checkOutputFile(tl *Timeline) {
	if tl.Output.File == "" {
		return
	}
	out := r.abs(tl.Output.File)
	outInfo, outErr := os.Stat(out)
	for _, name := range slices.Sorted(maps.Keys(r.file.Media)) {
		media := r.abs(r.file.Media[name])
		same := media == out
		if !same && outErr == nil {
			info, err := os.Stat(media)
			same = err == nil && os.SameFile(outInfo, info)
		}
		if same {
			r.d.errorf(CodeOutputConflict, fieldPath{"output", "file"}, "output file %s is the media file %q; choose another name", tl.Output.File, name)
			return
		}
	}
}

// abs resolves a path written in the project file.
func (r *resolver) abs(path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.dir, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return abs
}

// String summarises the timeline for `check`.
func (tl *Timeline) String() string {
	n := tl.Frames()
	return fmt.Sprintf("%d clips, %d frames (%s) at %dx%d, %d fps", len(tl.Clips()), n, frameSeconds(n, tl.FPS), tl.Width, tl.Height, tl.FPS)
}
