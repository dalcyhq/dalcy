package project

import (
	"slices"
	"strconv"
)

// VideoCodec describes one video encoder the output can use. The tables below are the only place that names an
// encoder, its ranges and its defaults; the compiler, the checks and `dalcy guide` read them.
type VideoCodec struct {
	// Name is the project file's `output.video.codec`.
	Name string
	// Encoder is the ffmpeg encoder name.
	Encoder string
	// ProbeName is the codec name ffprobe reports for a file made with the encoder.
	ProbeName string
	// CRFMax is the highest crf value; the lowest is 0.
	CRFMax int
	// DefaultCRF, DefaultPreset and DraftPreset are the quality and speed settings used when the project names
	// none, and the fastest setting for `--draft`.
	DefaultCRF    int
	DefaultPreset string
	DraftPreset   string
	// Presets lists the accepted preset values, slowest first.
	Presets []string
	// PresetFlag is the ffmpeg option that takes the preset, and PresetScale names its scale in messages.
	PresetFlag  string
	PresetScale string
	// Extra are fixed encoder options placed after the crf.
	Extra []string
	// Threads is set when the encoder takes `-threads:v` (SVT-AV1 manages its own).
	Threads bool
	// MP4Tag is the sample entry tag an MP4 file needs for QuickTime and Safari to play it.
	MP4Tag string
	// ChunkJoin is set when MPEG-TS parts of the codec join without encoding again, tested with the pinned FFmpeg.
	ChunkJoin bool
}

var x264Presets = []string{"placebo", "veryslow", "slower", "slow", "medium", "fast", "faster", "veryfast", "superfast", "ultrafast"}

// DefaultVideoCodec and DefaultAudioCodec are used when the project names no codec.
const (
	DefaultVideoCodec = "h264"
	DefaultAudioCodec = "aac"
)

// VideoCodecs lists the video codecs by project name.
var VideoCodecs = []VideoCodec{
	{Name: "h264", Encoder: "libx264", ProbeName: "h264", CRFMax: 51, DefaultCRF: 18, DefaultPreset: "medium",
		DraftPreset: "ultrafast", Presets: x264Presets, PresetFlag: "-preset", PresetScale: "x264", Threads: true, ChunkJoin: true},
	{Name: "h265", Encoder: "libx265", ProbeName: "hevc", CRFMax: 51, DefaultCRF: 22, DefaultPreset: "medium",
		DraftPreset: "ultrafast", Presets: x264Presets, PresetFlag: "-preset", PresetScale: "x264", Extra: []string{"-x265-params", "log-level=error"},
		Threads: true, MP4Tag: "hvc1", ChunkJoin: true},
	{Name: "av1", Encoder: "libsvtav1", ProbeName: "av1", CRFMax: 63, DefaultCRF: 30, DefaultPreset: "8",
		DraftPreset: "12", Presets: numbers(0, 13), PresetFlag: "-preset",
		PresetScale: "SVT-AV1, lower is slower"},
	{Name: "vp9", Encoder: "libvpx-vp9", ProbeName: "vp9", CRFMax: 63, DefaultCRF: 30, DefaultPreset: "2",
		DraftPreset: "8", Presets: numbers(0, 8), PresetFlag: "-cpu-used",
		PresetScale: "libvpx cpu-used, lower is slower", Extra: []string{"-b:v", "0", "-row-mt", "1"}, Threads: true},
}

// AudioCodec describes one audio encoder.
type AudioCodec struct {
	Name, Encoder, ProbeName string
	// DefaultBitrate is the bitrate used when the project names none.
	DefaultBitrate string
	// Rates lists the sample rates the encoder accepts; nil means any.
	Rates []int
}

// AudioCodecs lists the audio codecs by project name.
var AudioCodecs = []AudioCodec{
	{Name: "aac", Encoder: "aac", ProbeName: "aac", DefaultBitrate: "192k"},
	{Name: "opus", Encoder: "libopus", ProbeName: "opus", DefaultBitrate: "128k", Rates: []int{8000, 12000, 16000, 24000, 48000}},
}

// Container describes an output file type, chosen by the file's extension.
type Container struct {
	// Ext is the extension without the dot.
	Ext string
	// Formats is what ffprobe reports as `format_name` for a file of this type.
	Formats string
	// Video and Audio list the project codec names the container holds.
	Video, Audio []string
	// FastStart is set when `-movflags +faststart` applies.
	FastStart bool
}

// Containers lists the output file types.
var Containers = []Container{
	{Ext: "mp4", Formats: "mov,mp4,m4a,3gp,3g2,mj2", Video: []string{"h264", "h265", "av1", "vp9"}, Audio: []string{"aac", "opus"}, FastStart: true},
	{Ext: "mkv", Formats: "matroska,webm", Video: []string{"h264", "h265", "av1", "vp9"}, Audio: []string{"aac", "opus"}},
	{Ext: "webm", Formats: "matroska,webm", Video: []string{"av1", "vp9"}, Audio: []string{"opus"}},
}

// LookupVideo returns the video codec called name.
func LookupVideo(name string) (*VideoCodec, bool) {
	i := slices.IndexFunc(VideoCodecs, func(c VideoCodec) bool { return c.Name == name })
	if i < 0 {
		return nil, false
	}
	return &VideoCodecs[i], true
}

// LookupAudio returns the audio codec called name.
func LookupAudio(name string) (*AudioCodec, bool) {
	i := slices.IndexFunc(AudioCodecs, func(c AudioCodec) bool { return c.Name == name })
	if i < 0 {
		return nil, false
	}
	return &AudioCodecs[i], true
}

// LookupContainer returns the container for an extension without the dot.
func LookupContainer(ext string) (*Container, bool) {
	i := slices.IndexFunc(Containers, func(c Container) bool { return c.Ext == ext })
	if i < 0 {
		return nil, false
	}
	return &Containers[i], true
}

// JoinableVideoCodecs names the video codecs `--chunks` can join.
func JoinableVideoCodecs() []string {
	var names []string
	for _, c := range VideoCodecs {
		if c.ChunkJoin {
			names = append(names, c.Name)
		}
	}
	return names
}

// ContainerExts lists the container extensions with their dot.
func ContainerExts() []string {
	var exts []string
	for _, c := range Containers {
		exts = append(exts, "."+c.Ext)
	}
	return exts
}

func numbers(from, to int) []string {
	var s []string
	for i := from; i <= to; i++ {
		s = append(s, strconv.Itoa(i))
	}
	return s
}
