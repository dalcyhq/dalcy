package project

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

// A render at 1920x1080 takes about 0.8 GB, plus 40 MB for each clip, which has its own input, and 200 MB for each
// video track above the first. WarnClips is the clip count above which that passes about 3 GB; an upper video track
// counts as upperTrackClips clips.
const (
	WarnClips       = 50
	upperTrackClips = 5
)

// Prober describes media files. *ffmpeg.Prober implements it.
type Prober interface {
	Probe(ctx context.Context, path string) (*ffmpeg.MediaInfo, error)
}

// Timeline is a validated project with every time resolved to a frame number at FPS and every clip placed.
type Timeline struct {
	// Files maps the names of the trackers, mattes, LUTs and captions of the project to the paths that the loader opened.
	// Clip media, which it only probes, is not listed.
	Files map[string]string `json:"-"`
	// File is the project file path as given to Load, and Dir the directory media paths are relative to.
	File string
	Dir  string

	FPS       int
	Width     int
	Height    int
	AudioRate int
	Output    ResolvedOutput
	// FullDecode makes every source decode from its first frame. It is a run option, not part of the project.
	FullDecode bool
	Tracks     []*PlacedTrack
	// Revision names the bytes of the project file this timeline was read from.
	Revision string
	// Steps are the project's ops, in order. Tracks describe the program before them.
	Steps []Step
	// Captions is the caption file to burn in, or nil.
	Captions *Captions
}

// ResolvedOutput holds the output settings with defaults filled in. File is relative to Timeline.Dir unless
// absolute.
type ResolvedOutput struct {
	File       string
	VideoCodec string
	CRF        int
	Preset     string
	// Hardware is `output.video.hardware`, empty for software encoding. CRF and Preset then hold the hardware
	// encoder's quality value and preset.
	Hardware string
	// Profile is the profile of an edit or archive video codec, and empty for the others.
	Profile      string
	AudioCodec   string
	AudioBitrate string
	// Container is the output file's extension without the dot, lower case.
	Container string
	// Loudness is the target loudness in LUFS of the mix, or nil to leave it as mixed.
	Loudness *float64
	// Limiter reports whether a limiter holds the mix under LimiterCeiling.
	Limiter bool
	// Copy is `output.copy`. CopyEncoding names the encoding settings the project wrote beside it, which a copy
	// cannot honour. Both are empty for a project without `copy`.
	Copy         bool     `json:",omitempty"`
	CopyEncoding []string `json:",omitempty"`
}

// PlacedTrack is a track whose clips have timeline positions, in timeline order.
type PlacedTrack struct {
	Name  string
	Kind  string
	Clips []*PlacedClip
	// Duck lowers this track's sound under another's, or is nil.
	Duck *PlacedDuck
	// Blend is the name of the track's blend mode, or empty when it stacks normally.
	Blend string
	// Compress evens out the level of this track's sound, or is nil.
	Compress *Compress
}

// PlacedDuck says that a track's sound is lowered by Amount dB while the sound of the track at index Key plays, with
// the lowering coming on over Attack and going off over Release milliseconds.
type PlacedDuck struct {
	Key             int
	Amount          float64
	Attack, Release float64
}

// Track kinds.
const (
	KindVideo = "video"
	KindAudio = "audio"
)

// ClipKind says where a clip's picture or sound comes from.
type ClipKind string

const (
	ClipMedia ClipKind = "media"
	ClipImage ClipKind = "image"
	ClipColor ClipKind = "color"
	ClipText  ClipKind = "text"
)

// PlacedClip is a clip with its source range and timeline position in frames at Timeline.FPS.
type PlacedClip struct {
	ID string
	// Path locates the clip in the project file, such as `tracks[0].clips[1]`.
	Path  string
	Kind  ClipKind
	Media string
	// File is the media path relative to Timeline.Dir unless absolute; it is empty for a color clip.
	File string
	Info *ffmpeg.MediaInfo
	// Seek is the clip's `seek: true`. SeekOK is set by the caller that has checked that the seek keeps the clip's
	// frames; SeekRefusal says why the check refused it, and is empty for a clip that was not checked.
	Seek, SeekOK bool
	SeekRefusal  string
	// Color is the `#RRGGBB` of a color clip, or of a text clip's letters.
	Color string
	// Text is the writing of a text clip. Font is a fontconfig name such as `DejaVu Sans:bold`, or the path of a font
	// file, relative to Timeline.Dir unless absolute. Size is in pixels of the output picture.
	Text, Font string
	Size       int
	// Look is a text clip's outline, shadow, box and placement.
	Look TitleLook
	// In and Out are source frames after converting the source to Timeline.FPS; Out is not included. For an image
	// or color clip In is 0 and Out is the clip length.
	In, Out int
	// Start is the first timeline frame.
	Start int
	// Transition is the kind of blend from the previous clip on the track, and Overlap its length in frames, during
	// which both clips play. Both are zero for a hard cut.
	Transition string
	Overlap    int
	// TransitionExpr is the canonical formula of a custom transition, and empty for any other kind.
	TransitionExpr string
	// Retime is the clip's speed, or nil to play at the speed of the source.
	Retime *Retime
	// Smooth is the clip's `smooth: true`: its retimed frames are interpolated, and Retime is a constant speed.
	Smooth bool
	// FitW and FitH are the size of the clip's picture after it is fitted to the output size, measured by the render's
	// own scale; they are 0 when it was not measured.
	FitW, FitH int
	// PictureChange says where the file's picture changes size, pixel aspect ratio or rotation before the clip's end,
	// or is empty when it does not or was not scanned.
	PictureChange string
	// Audio reports whether the clip plays the sound of its media.
	Audio bool
	// Volume is the level of that sound in dB; empty leaves it as it is.
	Volume Curve
	Effects
	Level *Level
	// Analysis is the stabilizing analysis of the clip, set by the command that ran it before the clip is compiled.
	Analysis *Analysis
	// SoundOffset is the time in the media file, in seconds from its start, of the clip's source time zero. On a
	// video track source times count from the first picture; on an audio track, from the first sample.
	SoundOffset float64
}

// Analysis is the result of the first pass of stabilizing: a motion file whose name and SHA-256 follow its content.
type Analysis struct {
	// File is relative to Timeline.Dir.
	File   string
	SHA256 string
}

// Length returns the clip length in frames.
func (c *PlacedClip) Length() int {
	if c.Retime != nil {
		return c.Retime.Frames
	}
	return c.Out - c.In
}

// End returns the timeline frame after the clip's last frame.
func (c *PlacedClip) End() int { return c.Start + c.Length() }

// Name returns the clip's id, or else its place in the project file.
func (c *PlacedClip) Name() string {
	if c.ID != "" {
		return c.ID
	}
	return c.Path
}

// BaseFrames returns the exclusive end frame of the picture the tracks compose, before any op.
func (tl *Timeline) BaseFrames() int {
	end := 0
	for _, t := range tl.Tracks {
		if t.Kind != KindVideo {
			continue
		}
		for _, c := range t.Clips {
			end = max(end, c.End())
		}
	}
	return end
}

// BaseSoundFrames returns the exclusive end frame of the sound the tracks mix, which audio tracks may carry past the
// picture, before any op.
func (tl *Timeline) BaseSoundFrames() int {
	end := tl.BaseFrames()
	for _, c := range tl.Clips() {
		end = max(end, c.End())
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
	return LoadIn(ctx, path, filepath.Dir(path), prober)
}

// LoadIn is Load for a project file that stands in for one in another directory: the media paths in it are
// relative to dir.
func LoadIn(ctx context.Context, path, dir string, prober Prober) (*Timeline, []Diagnostic, error) {
	return load(ctx, path, dir, prober, true, "")
}

// LoadInTo is LoadIn with output.file replaced by output, relative to dir, which is checked as output.file is.
func LoadInTo(ctx context.Context, path, dir string, prober Prober, output string) (*Timeline, []Diagnostic, error) {
	return load(ctx, path, dir, prober, true, output)
}

// LoadWithoutFonts is LoadIn for a command that writes caption text and draws nothing: it does not look for the font
// that burned-in captions in a CJK language need.
func LoadWithoutFonts(ctx context.Context, path, dir string, prober Prober) (*Timeline, []Diagnostic, error) {
	return load(ctx, path, dir, prober, false, "")
}

func load(ctx context.Context, path, dir string, prober Prober, fonts bool, output string) (*Timeline, []Diagnostic, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	f, src, ds := decode(path, data)
	if f == nil {
		return nil, ds, nil
	}
	if output != "" {
		f.Output.File = output
	}
	r := &resolver{ctx: ctx, prober: prober, file: f, d: &diag{src: src}, dir: dir,
		media: map[string]*ffmpeg.MediaInfo{}, reported: map[string]struct{}{}, fonts: fonts}
	tl := r.resolve(path)
	tl.Revision = Revision(data)
	tl.Files = r.files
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
	// files are the timeline's Files.
	files map[string]string
	// reported holds the media entries already found unfit for a use, so that each is named once.
	reported map[string]struct{}
	// fonts is whether the captions need a font that is installed.
	fonts bool
}

var sizeRe = regexp.MustCompile(`^(\d+)x(\d+)$`)

var bitrateRe = regexp.MustCompile(`^\d+[kM]?$`)

// maxTransitionSeconds is the longest blend ffmpeg's xfade renders.
const maxTransitionSeconds = 60

// TransitionKind is a kind of blend and the xfade transition that renders it.
type TransitionKind struct {
	Name  string
	XFade string
	// BaseOnly is set for a kind that paints opaque black outside the picture, which covers what lies below a track
	// above the first; such a kind is refused there.
	BaseOnly bool
	// Custom is set for the kind whose picture is a formula, written in `expr`.
	Custom bool
	// PaintsClear is set for a kind that dips to a colour, which it paints over a fully transparent base on a track
	// above the first. Such a kind is allowed there.
	PaintsClear bool
}

// transitionTable lists the supported blends. A wipe or slide is named for the way its edge moves. An editor's
// dissolve is xfade's `fade`, and xfade's own `dissolve`, which swaps scattered pixels, is `scatter`.
var transitionTable = func() []TransitionKind {
	t := []TransitionKind{{Name: "dissolve", XFade: "fade"}}
	for _, n := range strings.Fields(`wipeleft wiperight wipeup wipedown fadeblack fadewhite slideleft slideright
		slideup slidedown circleopen circleclose`) {
		t = append(t, TransitionKind{Name: n, XFade: n, PaintsClear: n == "fadeblack" || n == "fadewhite"})
	}
	t = append(t, TransitionKind{Name: "scatter", XFade: "dissolve"})
	for _, n := range strings.Fields(`circlecrop rectcrop distance radial smoothleft smoothright smoothup smoothdown
		vertopen vertclose horzopen horzclose pixelize diagtl diagtr diagbl diagbr hlslice hrslice vuslice vdslice
		hblur fadegrays wipetl wipetr wipebl wipebr squeezeh squeezev zoomin fadefast fadeslow hlwind hrwind vuwind
		vdwind coverleft coverright coverup coverdown revealleft revealright revealup revealdown`) {
		t = append(t, TransitionKind{Name: n, XFade: n, BaseOnly: n == "circlecrop" || n == "rectcrop"})
	}
	// A formula acts on each plane alone, and above the first track the planes are premultiplied colour and alpha, so
	// the result there is not the blend the formula describes.
	t = append(t, TransitionKind{Name: "custom", XFade: "custom", BaseOnly: true, Custom: true})
	return t
}()

// transitionKinds are the names of the supported blends.
var transitionKinds = func() []string {
	names := make([]string, len(transitionTable))
	for i, k := range transitionTable {
		names[i] = k.Name
	}
	return names
}()

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (r *resolver) resolve(path string) *Timeline {
	f := r.file
	root := fieldPath{}
	tl := &Timeline{File: path, Dir: r.dir}

	if f.Version != FormatVersion {
		if f.Version == 0 {
			r.d.errorf(CodeVersion, root.child("version"), "missing file format version; add `version: %d`", FormatVersion)
		} else {
			r.d.errorf(CodeVersion, root.child("version"), "file format version %d is not supported; this dalcy reads version %d", f.Version, FormatVersion)
		}
	}
	r.resolveOutput(tl)
	r.resolveTracks(tl)
	// Ops are measured against the composed program, so they are read only when it is sound.
	if !HasErrors(r.d.out) {
		r.resolveOps(tl)
		r.checkEditSize(tl)
	}
	r.resolveCaptions(tl)
	r.checkOutputFile(tl)
	return tl
}

func (r *resolver) resolveOutput(tl *Timeline) {
	o := r.file.Output
	op := fieldPath{"output"}

	if o.File == "" {
		r.d.errorf(CodeRequired, op.child("file"), "output file is required")
	}
	if o.File != "" {
		tl.Output.File = o.File
		if hasParent(o.File) {
			tl.Output.File = r.cleanedInput(o.File)
		}
	}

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
	vc, ok := LookupVideo(cmp.Or(o.Video.Codec, DefaultVideoCodec))
	if !ok {
		r.d.errorf(CodeUnsupported, vp.child("codec"), "video codec %q is not supported; use %s", o.Video.Codec, codecNames(VideoCodecs, func(c VideoCodec) string { return c.Name }))
		vc, _ = LookupVideo(DefaultVideoCodec)
	}
	tl.Output.VideoCodec = vc.Name
	if len(vc.Profiles) > 0 {
		r.resolveEditVideo(tl, vp, o.Video, vc)
	} else {
		r.resolveVideoQuality(tl, vp, o.Video, vc)
	}

	ap := op.child("audio")
	ac, ok := LookupAudio(cmp.Or(o.Audio.Codec, DefaultAudioCodec))
	if !ok {
		r.d.errorf(CodeUnsupported, ap.child("codec"), "audio codec %q is not supported; use %s", o.Audio.Codec, codecNames(AudioCodecs, func(c AudioCodec) string { return c.Name }))
		ac, _ = LookupAudio(DefaultAudioCodec)
	}
	tl.Output.AudioCodec = ac.Name
	if _, err := ac.Output(tl.AudioRate); err != nil && !o.Copy {
		fix := "change audio_rate"
		if others := AudioCodecsAt(tl.AudioRate); len(others) > 0 {
			fix += " or use " + strings.Join(others, " or ")
		}
		r.d.errorf(CodeInvalid, op.child("audio_rate"), "%v; %s", err, fix)
	}
	tl.Output.Container = strings.ToLower(strings.TrimPrefix(filepath.Ext(tl.Output.File), "."))
	// A copy keeps the source's codecs, so the codec defaults say nothing about the container; CopyCut compares them.
	if !o.Copy {
		r.checkContainer(tl, op, vc, ac)
	}
	if o.Copy {
		tl.Output.Copy = true
		tl.Output.CopyEncoding = copyEncoding(o)
	}
	if l := o.Loudness; l != nil {
		if !(*l >= -70 && *l <= -5) {
			r.d.errorf(CodeInvalid, op.child("loudness"), "loudness %g LUFS is outside -70 to -5", *l)
		}
		tl.Output.Loudness = l
	}
	tl.Output.Limiter = o.Limiter
	tl.Output.AudioBitrate = ac.DefaultBitrate
	if o.Audio.Bitrate != "" && ac.Lossless() {
		r.d.errorf(CodeInvalid, ap.child("bitrate"), "%s has no bitrate; it writes every sample whole", ac.Name)
	} else if o.Audio.Bitrate != "" {
		if !bitrateRe.MatchString(o.Audio.Bitrate) {
			r.d.errorf(CodeInvalid, ap.child("bitrate"), "invalid bitrate %q, such as 192k", o.Audio.Bitrate)
		}
		tl.Output.AudioBitrate = o.Audio.Bitrate
	}
}

// resolveHardware returns the hardware encoder that `output.video.hardware` names for the codec, or nil when the
// field is unset or the codec has none. The picture size is not checked here, because the loader serves commands that
// encode nothing; compile.HardwareRefusal checks the size a render encodes.
func (r *resolver) resolveHardware(vp fieldPath, vc *VideoCodec, name string) *HardwareEncoder {
	hp := vp.child("hardware")
	switch {
	case name == "":
		return nil
	case name != HardwareNVENC:
		r.d.errorf(CodeUnsupported, hp, "hardware encoder %q is not supported; use %s", name, HardwareNVENC)
	case vc.NVENC == nil:
		r.d.errorf(CodeUnsupported, hp, "%s has no NVENC encoder; remove hardware or use %s", vc.Name, nvencCodecs())
	default:
		return vc.NVENC
	}
	return nil
}

// nvencCodecs names the codecs that have an NVENC encoder.
func nvencCodecs() string {
	var names []string
	for _, c := range VideoCodecs {
		if c.NVENC != nil {
			names = append(names, c.Name)
		}
	}
	return strings.Join(names, ", ")
}

// resolveVideoQuality sets the crf and preset of an encoder that has them, software or hardware.
func (r *resolver) resolveVideoQuality(tl *Timeline, vp fieldPath, v VideoOutput, vc *VideoCodec) {
	if v.Profile != "" {
		r.d.errorf(CodeInvalid, vp.child("profile"), "%s has no profiles; profile is for %s", vc.Name, strings.Join(EditCodecNames(), ", "))
	}
	tl.Output.CRF = vc.DefaultCRF
	tl.Output.Preset = vc.DefaultPreset
	crfMin, crfMax, presets, presetScale := 0, vc.CRFMax, vc.Presets, vc.PresetScale
	if hw := r.resolveHardware(vp, vc, v.Hardware); hw != nil {
		tl.Output.Hardware = v.Hardware
		tl.Output.CRF, tl.Output.Preset = hw.DefaultCQ, hw.DefaultPreset
		crfMin, crfMax, presets, presetScale = 1, hw.CQMax, hw.Presets, hw.Encoder+", p1 is fastest"
	}
	if v.CRF != nil {
		tl.Output.CRF = *v.CRF
		if tl.Output.CRF < crfMin || tl.Output.CRF > crfMax {
			r.d.errorf(CodeInvalid, vp.child("crf"), "crf %d is outside %d-%d for %s", tl.Output.CRF, crfMin, crfMax, vc.Name)
		}
	}
	if v.Preset != "" {
		if !slices.Contains(presets, v.Preset) {
			r.d.errorf(CodeInvalid, vp.child("preset"), "unknown %s preset %q (%s); use %s", vc.Name, v.Preset, presetScale,
				strings.Join(presets, ", "))
		}
		tl.Output.Preset = v.Preset
	}
}

// resolveEditVideo sets the profile of an edit or archive codec and refuses the settings it has no use for and a
// picture it cannot write.
func (r *resolver) resolveEditVideo(tl *Timeline, vp fieldPath, v VideoOutput, vc *VideoCodec) {
	if v.CRF != nil {
		r.d.errorf(CodeInvalid, vp.child("crf"), "%s has no crf; its quality is the profile, one of %s", vc.Name, strings.Join(vc.ProfileNames(), ", "))
	}
	r.resolveHardware(vp, vc, v.Hardware) // an edit codec has no hardware encoder, so a named one is refused
	if v.Preset != "" {
		r.d.errorf(CodeInvalid, vp.child("preset"), "%s has no preset; its quality is the profile, one of %s", vc.Name, strings.Join(vc.ProfileNames(), ", "))
	}
	p, ok := vc.LookupProfile(v.Profile)
	if !ok {
		r.d.errorf(CodeInvalid, vp.child("profile"), "unknown %s profile %q; use %s", vc.Name, v.Profile, strings.Join(vc.ProfileNames(), ", "))
		return
	}
	tl.Output.Profile = p.Name
	if tl.Width > 0 && tl.Height > 0 && (tl.Width < vc.MinWidth || tl.Height < vc.MinHeight) {
		r.d.errorf(CodeInvalid, fieldPath{"output", "size"}, "%s writes pictures of at least %dx%d, not %dx%d", vc.Name, vc.MinWidth, vc.MinHeight, tl.Width, tl.Height)
	}
}

// EditCodecNames lists the video codecs that take a profile.
func EditCodecNames() []string {
	var names []string
	for _, c := range VideoCodecs {
		if len(c.Profiles) > 0 {
			names = append(names, c.Name)
		}
	}
	return names
}

// checkEditSize refuses a render of an edit or archive codec whose size bound (EditFileBytes) passes MaxEditFileBytes. It runs
// once the timeline's length is known.
func (r *resolver) checkEditSize(tl *Timeline) {
	vc, _ := LookupVideo(tl.Output.VideoCodec)
	ac, _ := LookupAudio(tl.Output.AudioCodec)
	if len(vc.Profiles) == 0 || ac == nil {
		return
	}
	p, ok := vc.LookupProfile(tl.Output.Profile)
	if !ok {
		return
	}
	est := EditFileBytes(vc, p, ac, tl.Width, tl.Height, tl.Frames(), tl.SoundFrames(), tl.FPS, tl.AudioRate)
	if est > MaxEditFileBytes {
		r.d.errorf(CodeInvalid, fieldPath{"output"}.child("video").child("profile"),
			"%s %s at %dx%d for %d frames with %s sound has a size bound of %s, over the limit of %s; use a shorter timeline, a smaller size or a lower profile",
			vc.Name, p.Name, tl.Width, tl.Height, tl.Frames(), ac.Name, byteSize(est), byteSize(MaxEditFileBytes))
	}
}

func byteSize(n uint64) string {
	if n == math.MaxUint64 {
		return "more than 16 EiB"
	}
	return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
}

// copyEncoding names the encoding settings that o sets; `output.copy` refuses all of them.
func copyEncoding(o Output) []string {
	var set []string
	for _, f := range []struct {
		name string
		set  bool
	}{
		{"output.video.codec", o.Video.Codec != ""}, {"output.video.crf", o.Video.CRF != nil},
		{"output.video.preset", o.Video.Preset != ""}, {"output.video.hardware", o.Video.Hardware != ""},
		{"output.video.profile", o.Video.Profile != ""}, {"output.audio.codec", o.Audio.Codec != ""},
		{"output.audio.bitrate", o.Audio.Bitrate != ""}, {"output.loudness", o.Loudness != nil}, {"output.limiter", o.Limiter},
	} {
		if f.set {
			set = append(set, f.name)
		}
	}
	return set
}

func codecNames[T any](list []T, name func(T) string) string {
	var names []string
	for _, c := range list {
		names = append(names, name(c))
	}
	return strings.Join(names, ", ")
}

// checkContainer sets the container from the output file's extension and refuses a codec it cannot hold. An
// extension that is none of the containers keeps working for the default codecs, as it did before the others existed.
func (r *resolver) checkContainer(tl *Timeline, op fieldPath, vc *VideoCodec, ac *AudioCodec) {
	c, ok := LookupContainer(tl.Output.Container)
	switch {
	case !ok && vc.Name == DefaultVideoCodec && ac.Name == DefaultAudioCodec:
	case !ok:
		r.d.errorf(CodeUnsupported, op.child("file"), "output file %q must end in %s for %s with %s", tl.Output.File,
			strings.Join(ContainerExts(), ", "), vc.Name, ac.Name)
	case !slices.Contains(c.Video, vc.Name):
		r.d.errorf(CodeUnsupported, op.child("file"), ".%s holds %s, not %s; change the codec or the file name", c.Ext, strings.Join(c.Video, ", "), vc.Name)
	case !slices.Contains(c.Audio, ac.Name):
		r.d.errorf(CodeUnsupported, op.child("file"), ".%s holds %s sound, not %s; change the codec or the file name", c.Ext, strings.Join(c.Audio, ", "), ac.Name)
	}
}

func (r *resolver) resolveTracks(tl *Timeline) {
	tp := fieldPath{"tracks"}
	if len(r.file.Tracks) == 0 {
		r.d.errorf(CodeEmptyTimeline, tp, "the project has no tracks; add a video track with clips")
		return
	}
	ids := map[string]fieldPath{}
	clips := 0
	placed := make([]*PlacedTrack, len(r.file.Tracks))
	for i, t := range r.file.Tracks {
		p := tp.index(i)
		switch {
		case t.Kind == "":
			r.d.errorf(CodeRequired, p.child("kind"), "track kind is required: `video` or `audio`")
		case t.Kind != KindVideo && t.Kind != KindAudio:
			r.d.errorf(CodeUnsupported, p.child("kind"), "track kind %q is not supported; use `video` or `audio`", t.Kind)
		case i == 0 && t.Kind != KindVideo:
			r.d.errorf(CodeInvalid, p.child("kind"), "the first track is `kind: video`; it is the bottom of the picture")
		default:
			clips += len(t.Clips)
			placed[i] = r.placeTrack(tl, p, t, ids, i > 0 && t.Kind == KindVideo)
			placed[i].Blend = r.trackBlend(p, t, i)
			tl.Tracks = append(tl.Tracks, placed[i])
			if i > 0 {
				r.noUpperStabilize(p, t, placed[i])
			} else {
				r.noBaseKey(p, t, placed[i])
			}
		}
	}
	r.ducks(tl, tp, placed)
	r.trackCompress(tp, placed)
	upper := -1
	for _, t := range tl.Tracks {
		if t.Kind == KindVideo {
			upper++
		}
	}
	if clips+upperTrackClips*max(0, upper) > WarnClips {
		r.d.warnf(CodeClipCount, tp, "%d clips and %d upper video tracks; a render may need more than 3 GB of memory at 1920x1080",
			clips, max(0, upper))
	}
}

// placeTrack places the clips of one track; upper is set for a video track above the first. ids holds the clip ids already used anywhere in the project.
func (r *resolver) placeTrack(tl *Timeline, tp fieldPath, t Track, ids map[string]fieldPath, upper bool) *PlacedTrack {
	pt := &PlacedTrack{Name: t.Name, Kind: t.Kind}
	if len(t.Clips) == 0 {
		r.d.errorf(CodeEmptyTimeline, tp.child("clips"), "the track has no clips")
		return pt
	}
	// prev is the clip placed just before; it is nil at the start and after a clip that could not be placed.
	var prev *PlacedClip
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
		pc := r.placeClip(tl, t.Kind, p, c, end)
		if pc != nil && c.Transition != nil && !r.join(tl, p, c, pc, prev, i == 0, upper) {
			pc = nil
		}
		prev = pc
		if pc == nil {
			continue
		}
		pt.Clips = append(pt.Clips, pc)
		end = pc.End()
	}
	return pt
}

// join starts pc early by the length of its transition, so that it blends with prev. It reports whether the
// transition is valid.
func (r *resolver) join(tl *Timeline, p fieldPath, c Clip, pc, prev *PlacedClip, first, upper bool) bool {
	tp := p.child("transition")
	kind := c.Transition.Kind
	switch {
	case first:
		r.d.errorf(CodeTransition, tp, "the first clip of a track has no previous clip to blend with")
		return false
	case !slices.Contains(transitionKinds, kind):
		r.d.errorf(CodeTransition, tp.child("kind"), "unknown transition %q; use %s", kind, strings.Join(transitionKinds, ", "))
		return false
	case upper && TransitionCustom(kind):
		r.d.errorf(CodeTransition, tp.child("kind"), "a custom formula acts on each plane of the premultiplied picture on its own, "+
			"so its result is not exact on a video track above the first; use a built-in kind there")
		return false
	case upper && TransitionBaseOnly(kind):
		r.d.errorf(CodeTransition, tp.child("kind"), "%s paints opaque black where a clip is clear, so it is refused on a video track above the first; "+
			"use another kind there", kind)
		return false
	}
	expr, ok := r.formula(tp, c.Transition)
	if !ok {
		return false
	}
	length, ok := r.frame(tl, tp.child("length"), c.Transition.Length, true)
	if !ok || prev == nil {
		return false
	}
	switch {
	case length <= 0:
		r.d.errorf(CodeTransition, tp.child("length"), "length (%s) must be at least one frame", c.Transition.Length)
	case length > maxTransitionSeconds*tl.FPS:
		r.d.errorf(CodeTransition, tp.child("length"), "a transition may last at most %d seconds", maxTransitionSeconds)
	case length > prev.Length() || length > pc.Length():
		r.d.errorf(CodeTransition, tp.child("length"), "%d frames is longer than a clip it joins (%d and %d frames)",
			length, prev.Length(), pc.Length())
	case prev.Overlap+length > prev.Length():
		r.d.errorf(CodeTransition, tp.child("length"), "the previous clip is %d frames, too short for its %d-frame "+
			"transition and this %d-frame one", prev.Length(), prev.Overlap, length)
	default:
		pc.Transition, pc.Overlap, pc.TransitionExpr = kind, length, expr
		pc.Start -= length
		return true
	}
	return false
}

// formula checks the `expr` of a transition and returns its canonical text, empty for a kind without a formula.
func (r *resolver) formula(tp fieldPath, t *Transition) (string, bool) {
	switch {
	case !TransitionCustom(t.Kind) && t.Expr != nil:
		r.d.errorf(CodeTransition, tp.child("expr"), "only the `custom` kind takes `expr`")
		return "", false
	case !TransitionCustom(t.Kind):
		return "", true
	case t.Expr == nil:
		r.d.errorf(CodeTransition, tp.child("expr"), "a custom transition needs `expr`, its formula")
		return "", false
	}
	canonical, err := ParseTransitionExpr(*t.Expr)
	if err != nil {
		r.d.errorf(CodeTransition, tp.child("expr"), "%v", err)
	}
	return canonical, err == nil
}

// placeClip resolves one clip of a track of the given kind. prevEnd is the end frame of the previous clip on the
// track. It returns nil when the clip has errors that prevent placing it.
func (r *resolver) placeClip(tl *Timeline, kind string, p fieldPath, c Clip, prevEnd int) *PlacedClip {
	pc := &PlacedClip{ID: c.ID, Path: p.String(), Kind: ClipMedia, Media: c.Media, Color: c.Color}
	switch {
	case c.Text != "":
		pc.Kind = ClipText
	case c.Color != "":
		pc.Kind = ClipColor
	case isImage(r.file.Media[c.Media]):
		pc.Kind = ClipImage
	}
	if kind == KindAudio && pc.Kind != ClipMedia {
		r.d.errorf(CodeInvalid, p, "an audio track takes media clips with sound, not %s clips", pc.Kind)
		return nil
	}

	if c.Style != nil && pc.Kind != ClipText {
		r.d.errorf(CodeInvalid, p.child("style"), "only a text clip takes `style`")
		return nil
	}

	var ok bool
	switch pc.Kind {
	case ClipMedia:
		ok = r.sourceRange(tl, kind, p, c, pc)
	default:
		ok = r.stillRange(tl, p, c, pc)
	}

	pc.Start = prevEnd
	switch {
	case c.At != "" && c.Transition != nil:
		// Refused before `at` is read and before join, so its value and the clip's place give the same message.
		r.d.errorf(CodeTransition, p.child("at"), "a clip with a transition takes no `at`, because the transition starts it inside the previous clip; remove `at`")
		ok = false
	case c.At != "":
		at, atOK := r.frame(tl, p.child("at"), c.At, true)
		if !atOK {
			return nil
		}
		if at < prevEnd {
			r.d.errorf(CodeOverlap, p.child("at"), "the clip starts at frame %d, before the previous clip ends at frame %d", at, prevEnd)
			ok = false
		}
		pc.Start = at
	}

	// A clip whose range could not be read has no length to place keys in.
	if !ok {
		return nil
	}
	if c.Volume != nil {
		if pc.Kind != ClipMedia {
			article := "a"
			if pc.Kind == ClipImage {
				article = "an"
			}
			r.d.errorf(CodeInvalid, p.child("volume"), "%s %s clip has no sound to set the volume of", article, pc.Kind)
			ok = false
		} else {
			var good bool
			pc.Volume, good = r.curve(tl, p.child("volume"), c.Volume, level, pc.Length())
			ok = good
		}
	}
	ok = r.effects(tl, kind, p, c, pc) && ok
	if !ok {
		return nil
	}
	return pc
}

// sourceRange resolves the `in` and `out` of a media clip.
func (r *resolver) sourceRange(tl *Timeline, kind string, p fieldPath, c Clip, pc *PlacedClip) bool {
	ok := true
	if c.Length != "" {
		r.d.errorf(CodeInvalid, p.child("length"), "a media clip takes `in` and `out`, not `length`")
		ok = false
	}
	if c.Media == "" {
		r.d.errorf(CodeRequired, p.child("media"), "media is required (or `color` for a color clip)")
		return false
	}
	pc.Info, pc.File = r.probeMedia(c.Media, p.child("media"))
	if pc.Info != nil {
		ok = r.fits(pc.Info, kind, c.Media) && ok
	}

	in, inOK := r.frame(tl, p.child("in"), c.In, true)
	out, outOK := r.frame(tl, p.child("out"), c.Out, true)
	if !inOK || !outOK || tl.FPS <= 0 {
		return false
	}
	pc.In, pc.Out = in, out
	if in >= out {
		r.d.errorf(CodeRange, p.child("out"), "out (%s, frame %d) must be after in (%s, frame %d)", c.Out, out, c.In, in)
		ok = false
	}
	if pc.Info == nil || !ok {
		return false
	}
	avail := 0
	switch kind {
	case KindVideo:
		avail = pc.Info.Video.FramesAt(tl.FPS)
	default:
		avail = int(math.Round(pc.Info.Audio.Duration * float64(tl.FPS)))
	}
	if out > avail {
		r.d.errorf(CodeRange, p.child("out"), "out (%s, frame %d) is past the end of %s (%d frames at %d fps)",
			c.Out, out, c.Media, avail, tl.FPS)
		return false
	}
	pc.Audio = pc.Info.Audio != nil && (c.Audio == nil || *c.Audio)
	pc.Seek = c.Seek
	if c.Speed != nil && !r.speed(tl, p.child("speed"), c.Speed, pc) {
		return false
	}
	if c.Smooth && !r.smooth(tl, p.child("smooth"), kind, pc) {
		return false
	}
	switch {
	case !pc.Audio:
	case kind == KindAudio:
		pc.SoundOffset = pc.Info.Audio.StartTime - pc.Info.StartTime
	default:
		pc.SoundOffset = pc.Info.Video.StartTime - pc.Info.StartTime
	}
	return true
}

// fits reports whether a media file has what a media clip on a track of the given kind needs.
func (r *resolver) fits(info *ffmpeg.MediaInfo, kind, name string) bool {
	var code, format string
	switch {
	case kind == KindAudio && info.Audio == nil:
		code, format = CodeNoAudio, "media file %s has no sound"
	case kind == KindVideo && info.Video == nil:
		code, format = CodeNoVideo, "media file %s has no video stream"
	case kind == KindVideo && info.Video.Seconds() <= 0:
		code, format = CodeUnknownLength, "media file %s has no readable picture length; re-encode it (ffmpeg -i IN OUT.mp4)"
	default:
		return true
	}
	if _, ok := r.reported[kind+name]; !ok {
		r.reported[kind+name] = struct{}{}
		r.d.errorf(code, fieldPath{"media", name}, format, info.Path)
	}
	return false
}

// stillRange resolves an image, color or text clip, which has a `length` instead of a source range.
func (r *resolver) stillRange(tl *Timeline, p fieldPath, c Clip, pc *PlacedClip) bool {
	ok := true
	if c.In != "" || c.Out != "" || c.Audio != nil || c.Speed != nil || c.Seek || c.Smooth {
		r.d.errorf(CodeInvalid, p, "an image, color or text clip takes `length`, without `in`, `out`, `audio`, `speed`, `seek` or `smooth`")
		ok = false
	}
	switch {
	case pc.Kind == ClipImage:
		pc.Info, pc.File = r.probeMedia(c.Media, p.child("media"))
		ok = pc.Info != nil && r.fits(pc.Info, "image", c.Media) && ok
	case pc.Kind == ClipText:
		ok = r.textStyle(tl, p, c, pc) && ok
	case c.Media != "":
		r.d.errorf(CodeInvalid, p.child("media"), "a color clip takes no media")
		ok = false
	case !colorRe.MatchString(c.Color):
		r.d.errorf(CodeInvalid, p.child("color"), "invalid color %q; write #RRGGBB, such as \"#202020\"", c.Color)
		ok = false
	}
	length, lengthOK := r.frame(tl, p.child("length"), c.Length, true)
	if !lengthOK {
		return false
	}
	if length <= 0 {
		r.d.errorf(CodeRange, p.child("length"), "length (%s) must be at least one frame", c.Length)
		return false
	}
	pc.Out = length
	return ok
}

// textStyle fills in how a text clip's letters look.
func (r *resolver) textStyle(tl *Timeline, p fieldPath, c Clip, pc *PlacedClip) bool {
	if c.Media != "" || c.Color != "" {
		r.d.errorf(CodeInvalid, p, "a text clip takes no `media` or `color`; the letters' color goes in `style`")
		return false
	}
	s := TextStyle{}
	if c.Style != nil {
		s = *c.Style
	}
	pc.Text, pc.Font, pc.Size = c.Text, s.Font, s.Size
	if FontIsFile(pc.Font) {
		pc.Font = ffmpegName(r.dir, pc.Font)
	}
	if pc.Font == "" {
		pc.Font = "Sans"
	}
	if s.Size == 0 {
		pc.Size = max(1, tl.Height/12)
	}
	switch s.Color {
	case "", "white":
		pc.Color = "#ffffff"
	case "black":
		pc.Color = "#000000"
	default:
		pc.Color = s.Color
	}
	sp := p.child("style")
	look := r.titleLook(tl, sp, s, pc)
	switch {
	case !look:
		return false
	case s.Size < 0 || s.Size > 2000:
		r.d.errorf(CodeInvalid, sp.child("size"), "size is in pixels, from 1 to 2000")
	case !colorRe.MatchString(pc.Color):
		r.d.errorf(CodeInvalid, sp.child("color"), "invalid color %q; write #RRGGBB, white or black", s.Color)
	case FontIsFile(pc.Font) && !r.readable(pc.Font):
		r.d.errorf(CodeMediaFile, sp.child("font"), "font file %s is not a readable file", pc.Font)
	default:
		return true
	}
	return false
}

// FontIsFile reports whether a text clip's font names a file rather than a fontconfig font.
func FontIsFile(font string) bool {
	switch strings.ToLower(filepath.Ext(font)) {
	case ".ttf", ".otf", ".ttc":
		return true
	}
	return false
}

// isImage reports whether a media file is a still image, by its name.
func isImage(file string) bool {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".png", ".jpg", ".jpeg":
		return true
	}
	return false
}

// frame parses a time at p and converts it to a frame number, warning when it falls between frames.
func (r *resolver) frame(tl *Timeline, p fieldPath, text string, required bool) (int, bool) {
	t, n, ok := r.time(tl, p, text, required)
	if _, onGrid := t.Frame(tl.FPS); ok && !onGrid {
		r.d.warnf(CodeOffGrid, p, "%s falls between frames at %d fps; using frame %d (%s)", text, tl.FPS, n, frameSeconds(n, tl.FPS))
	}
	return n, ok
}

// time parses a time at p and gives the frame nearest to it too.
func (r *resolver) time(tl *Timeline, p fieldPath, text string, required bool) (Time, int, bool) {
	if text == "" {
		if required {
			r.d.errorf(CodeRequired, p, "a time is required, such as 2.5s or 60f")
		}
		return Time{}, 0, false
	}
	t, err := ParseTime(text)
	if err != nil {
		r.d.errorf(CodeTime, p, "%s", err)
		return Time{}, 0, false
	}
	if tl.FPS <= 0 {
		return Time{}, 0, false
	}
	n, _ := t.Frame(tl.FPS)
	if n > 1<<30 {
		r.d.errorf(CodeTime, p, "time %s is too large", text)
		return Time{}, 0, false
	}
	return t, int(n), true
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
		return info, r.input(rel)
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
	}
	if err != nil {
		info = nil
	}
	r.media[name] = info
	return info, r.input(rel)
}

// checkOutputFile refuses an output path that names one of the media files, which a render would overwrite.
func (r *resolver) checkOutputFile(tl *Timeline) {
	if tl.Output.File == "" {
		return
	}
	out := r.abs(tl.Output.File)
	outInfo, outErr := os.Stat(out)
	for _, name := range slices.Sorted(maps.Keys(r.file.Media)) {
		media := r.file.Media[name]
		// The loader opens an absolute media name as written, so it is not cleaned here.
		if !filepath.IsAbs(media) {
			media = r.abs(media)
		}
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
	return physicalAbs(filepath.Clean(path))
}

// String summarises the timeline for `check`.
func (tl *Timeline) String() string {
	n := tl.Frames()
	return fmt.Sprintf("%d clips, %d frames (%s) at %dx%d, %d fps", len(tl.Clips()), n, frameSeconds(n, tl.FPS), tl.Width, tl.Height, tl.FPS)
}

// ducks reads the `duck` of each track, once all tracks are placed. placed holds the placed track of each track of the
// file, nil for one that was not placed. A key is the one track of that name, other than the ducked track, with no
// `duck` of its own.
func (r *resolver) ducks(tl *Timeline, tp fieldPath, placed []*PlacedTrack) {
	for i, t := range r.file.Tracks {
		d := t.Duck
		if d == nil || placed[i] == nil {
			continue
		}
		dp := tp.index(i).child("duck")
		key := -1
		for j, k := range r.file.Tracks {
			if k.Name == d.Key && placed[j] != nil {
				if key >= 0 {
					key = -2
					break
				}
				key = j
			}
		}
		switch {
		case key == -2:
			r.d.errorf(CodeInvalid, dp.child("key"), "more than one track is named %q", d.Key)
		case key < 0 || key == i:
			r.d.errorf(CodeInvalid, dp.child("key"), "key %q must name another track", d.Key)
		case r.file.Tracks[key].Duck != nil:
			r.d.errorf(CodeInvalid, dp.child("key"), "track %q is itself ducked, so it cannot be a key", d.Key)
		case !(d.Amount >= 1 && d.Amount <= 40):
			r.d.errorf(CodeInvalid, dp.child("amount"), "write the amount in dB, from 1 to 40")
		case d.Attack != 0 && !(d.Attack >= 1 && d.Attack <= 2000), d.Release != 0 && !(d.Release >= 10 && d.Release <= 9000):
			r.d.errorf(CodeInvalid, dp, "attack is 1 to 2000 ms and release 10 to 9000 ms")
		default:
			placed[i].Duck = &PlacedDuck{Key: slices.Index(tl.Tracks, placed[key]), Amount: d.Amount,
				Attack: cmp.Or(d.Attack, 20), Release: cmp.Or(d.Release, 400)}
		}
	}
}

// noUpperStabilize refuses stabilize on a clip of an upper track: its picture is composed over transparency, and
// stabilizing works on opaque video only.
func (r *resolver) noUpperStabilize(tp fieldPath, t Track, pt *PlacedTrack) {
	for _, c := range pt.Clips {
		if c.Stabilize == nil {
			continue
		}
		for j, raw := range t.Clips {
			if raw.ID == c.ID && c.Path == tp.child("clips").index(j).String() {
				r.d.errorf(CodeEffect, tp.child("clips").index(j).child("effects"),
					"clip %s is on an upper track; stabilize works on opaque video on the first track only", c.Name())
			}
		}
	}
}
