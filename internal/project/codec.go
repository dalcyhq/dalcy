package project

import (
	"cmp"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"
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
	// NVENC is the NVIDIA hardware encoder for the codec, or nil when there is none.
	NVENC *HardwareEncoder
	// Profiles is set for an edit or archive codec. Such a codec has no crf, preset or threads: its quality comes from
	// the profile the project names, or DefaultProfile.
	Profiles       []VideoProfile
	DefaultProfile string
	// MinWidth and MinHeight are the smallest picture the encoder writes; below it ffmpeg writes no file.
	MinWidth, MinHeight int
	// Block is the side of the square blocks the encoder codes a picture in; a picture is counted at its size rounded up
	// to whole blocks, as the encoder pads it.
	Block int
	// FrameSlack is added to the per-pixel size of a frame: dnxhd rounds every frame up to a multiple of 4096 bytes.
	FrameSlack uint64
}

// HardwareNVENC is the one `output.video.hardware` value; unset means software encoding.
const HardwareNVENC = "nvenc"

// HardwareEncoder describes the hardware encoder of one codec. `crf` is passed as the encoder's constant quality
// value and `preset` as its p1 to p7 speed setting. The size limits come from the sweep in `docs/design.md`: the
// largest and smallest size at which a one-frame encode opened; zero means the table holds no limit and only the
// machine check decides.
type HardwareEncoder struct {
	// Encoder is the ffmpeg encoder name.
	Encoder string
	// CQMax is the highest constant quality value; the lowest is 1, because 0 means "automatic" to the encoder.
	CQMax, DefaultCQ int
	// DefaultPreset and DraftPreset are the speed settings used when the project names none, and for `--draft`.
	DefaultPreset, DraftPreset string
	// Presets lists the accepted preset values, slowest first.
	Presets []string
	// Extra are fixed encoder options placed after the quality value.
	Extra []string
	// MinWidth, MinHeight, MaxWidth and MaxHeight bound the output size.
	MinWidth, MinHeight, MaxWidth, MaxHeight int
}

// DraftHeight is the picture height of a draft render, which scales the picture down to it.
const DraftHeight = 480

// EncodedSize returns the size of the pictures a render encodes: the output size, or for a draft the size
// `scale=-2:DraftHeight` gives (the width rounded to an even number). Every check of what an encoder will be given
// reads this one function.
func EncodedSize(width, height int, draft bool) (int, int) {
	if !draft || height <= DraftHeight {
		return width, height
	}
	return max(2, int(math.Round(float64(width)*DraftHeight/float64(height)/2))*2), DraftHeight
}

var nvencPresets = []string{"p7", "p6", "p5", "p4", "p3", "p2", "p1"}

// nvenc builds the table row of a codec; the size limits are the measured ones.
func nvenc(encoder string, defaultCQ, minW, minH, maxW, maxH int) *HardwareEncoder {
	return &HardwareEncoder{Encoder: encoder, CQMax: 51, DefaultCQ: defaultCQ, DefaultPreset: "p5", DraftPreset: "p1",
		Presets: nvencPresets, Extra: []string{"-rc", "vbr", "-b:v", "0"}, MinWidth: minW, MinHeight: minH, MaxWidth: maxW, MaxHeight: maxH}
}

// Refusal returns why the encoder cannot write a picture of the given size, or "" when the table allows it.
func (h *HardwareEncoder) Refusal(w, ht int) string {
	switch {
	case w < h.MinWidth || ht < h.MinHeight:
		return fmt.Sprintf("%s cannot encode a picture smaller than %dx%d", h.Encoder, h.MinWidth, h.MinHeight)
	case h.MaxWidth > 0 && (w > h.MaxWidth || ht > h.MaxHeight):
		return fmt.Sprintf("%s cannot encode a picture larger than %dx%d", h.Encoder, h.MaxWidth, h.MaxHeight)
	}
	return ""
}

// VideoProfile is one profile of an edit or archive codec, every value measured with ffprobe on a named fixture.
type VideoProfile struct {
	// Name is the project file's `output.video.profile`.
	Name string
	// Args are the encoder options that choose the profile, placed after `-c:v`.
	Args []string
	// PixFmt is the `-pix_fmt` the compiler writes.
	PixFmt string
	// ProbePixFmt and ProbeProfile are what ffprobe reports for a file of the profile; ProbeProfile is empty when
	// ffprobe reports none. They differ from PixFmt where the encoder widens the picture, as ProRes 4444 does.
	ProbePixFmt, ProbeProfile string
	// Tag is the QuickTime sample entry tag of a .mov file of the profile.
	Tag string
	// MilliBytesPerPixel is the worst size of one picture pixel in thousandths of a byte, rounded up from the most any
	// frame of 2304 pixels or more took in the packet sweep (noise in every plane; for dnxhr, 640x360 or more).
	MilliBytesPerPixel uint64
	// FrameFloorBytes is the least a frame takes: the most a frame took at the sizes below that, which for dnxhr is the
	// frame at its smallest picture. A frame is estimated at the larger of this and its pixels' size.
	FrameFloorBytes uint64
}

// LookupProfile returns the profile called name; an empty name is the codec's default.
func (c *VideoCodec) LookupProfile(name string) (*VideoProfile, bool) {
	name = cmp.Or(name, c.DefaultProfile)
	i := slices.IndexFunc(c.Profiles, func(p VideoProfile) bool { return p.Name == name })
	if i < 0 {
		return nil, false
	}
	return &c.Profiles[i], true
}

// ProfileNames lists the profile names, default first.
func (c *VideoCodec) ProfileNames() []string {
	names := []string{c.DefaultProfile}
	for _, p := range c.Profiles {
		if p.Name != c.DefaultProfile {
			names = append(names, p.Name)
		}
	}
	return names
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
		DraftPreset: "ultrafast", Presets: x264Presets, PresetFlag: "-preset", PresetScale: "x264", Threads: true, ChunkJoin: true, NVENC: nvenc("h264_nvenc", 22, 146, 50, 4096, 4096)},
	{Name: "h265", Encoder: "libx265", ProbeName: "hevc", CRFMax: 51, DefaultCRF: 22, DefaultPreset: "medium",
		DraftPreset: "ultrafast", Presets: x264Presets, PresetFlag: "-preset", PresetScale: "x264", Extra: []string{"-x265-params", "log-level=error"},
		Threads: true, MP4Tag: "hvc1", ChunkJoin: true, NVENC: nvenc("hevc_nvenc", 27, 130, 34, 8192, 8192)},
	{Name: "av1", Encoder: "libsvtav1", ProbeName: "av1", CRFMax: 63, DefaultCRF: 30, DefaultPreset: "8",
		DraftPreset: "12", Presets: numbers(0, 13), PresetFlag: "-preset",
		PresetScale: "SVT-AV1, lower is slower", NVENC: nvenc("av1_nvenc", 30, 0, 0, 0, 0)},
	{Name: "vp9", Encoder: "libvpx-vp9", ProbeName: "vp9", CRFMax: 63, DefaultCRF: 30, DefaultPreset: "2",
		DraftPreset: "8", Presets: numbers(0, 8), PresetFlag: "-cpu-used",
		PresetScale: "libvpx cpu-used, lower is slower", Extra: []string{"-b:v", "0", "-row-mt", "1"}, Threads: true},
	{Name: "prores", Encoder: "prores_ks", ProbeName: "prores", DefaultProfile: "hq", MinWidth: 2, MinHeight: 2, Block: 16, Profiles: []VideoProfile{
		proRes("proxy", 0, "yuv422p10le", "yuv422p10le", "Proxy", "apco", 280, 336),
		proRes("lt", 1, "yuv422p10le", "yuv422p10le", "LT", "apcs", 550, 544),
		proRes("standard", 2, "yuv422p10le", "yuv422p10le", "Standard", "apcn", 770, 704),
		proRes("hq", 3, "yuv422p10le", "yuv422p10le", "HQ", "apch", 1100, 976),
		proRes("4444", 4, "yuv444p10le", "yuv444p12le", "4444", "ap4h", 1610, 1360),
		proRes("4444xq", 5, "yuv444p10le", "yuv444p12le", "XQ", "ap4x", 2380, 1936),
	}},
	{Name: "dnxhr", Encoder: "dnxhd", ProbeName: "dnxhd", DefaultProfile: "hq", MinWidth: MinDNxHRWidth, MinHeight: MinDNxHRHeight, Block: 16, FrameSlack: 4096,
		Profiles: []VideoProfile{
			dnxhr("lb", "yuv422p", "DNXHR LB", 100, 8192),
			dnxhr("sq", "yuv422p", "DNXHR SQ", 310, 8192),
			dnxhr("hq", "yuv422p", "DNXHR HQ", 450, 16384),
			dnxhr("hqx", "yuv422p10le", "DNXHR HQX", 450, 16384),
			dnxhr("444", "yuv444p10le", "DNXHR 444", 910, 28672),
		}},
	{Name: "ffv1", Encoder: "ffv1", ProbeName: "ffv1", DefaultProfile: "420", MinWidth: 4, MinHeight: 4, Block: 1, Profiles: []VideoProfile{
		ffv1("420", "yuv420p", 1620, 1408),
		ffv1("422-10", "yuv422p10le", 2290, 1856),
		ffv1("444", "yuv444p", 3370, 3456),
	}},
}

// MinDNxHRWidth and MinDNxHRHeight are the smallest picture the dnxhd encoder writes. A sweep of testsrc2 at 17 sizes
// wrote every size from 256x144 and from 1280x128, and ffmpeg refused 128x72 and 1280x64 with "input must be at least
// 256x120".
const (
	MinDNxHRWidth  = 256
	MinDNxHRHeight = 120
)

func proRes(name string, n int, pix, probePix, probe, tag string, milli, floor uint64) VideoProfile {
	return VideoProfile{Name: name, Args: []string{"-profile:v", strconv.Itoa(n)}, PixFmt: pix, ProbePixFmt: probePix,
		ProbeProfile: probe, Tag: tag, MilliBytesPerPixel: milli, FrameFloorBytes: floor}
}

func dnxhr(name, pix, probe string, milli, floor uint64) VideoProfile {
	return VideoProfile{Name: name, Args: []string{"-profile:v", "dnxhr_" + name}, PixFmt: pix, ProbePixFmt: pix,
		ProbeProfile: probe, Tag: "AVdh", MilliBytesPerPixel: milli, FrameFloorBytes: floor}
}

// ffv1 sets level 3, the multithreaded slice format. ffprobe reports no profile for it, and the file has no tag a
// check can read.
func ffv1(name, pix string, milli, floor uint64) VideoProfile {
	return VideoProfile{Name: name, Args: []string{"-level", "3"}, PixFmt: pix, ProbePixFmt: pix, MilliBytesPerPixel: milli,
		FrameFloorBytes: floor}
}

// EditMeasured names the fixtures behind the profile table, for the guide: every pixel format, profile name and tag
// was read with ffprobe from a file ffmpeg wrote from them, and the tests repeat that for every row.
const EditMeasured = "an ffmpeg testsrc2 picture (1280x720, 25 fps, 0.4 s) with a sine tone, each profile written and read back with ffprobe; " +
	"the frame sizes from noise in every plane and from a solid color over 5 to 15 sizes per profile, from the smallest picture to 1920x1080; " +
	"the smallest DNxHR picture from a sweep of 17 sizes"

// MaxEditFileBytes is the largest size bound (EditFileBytes) a render with an edit or archive codec may have. A project over it is
// refused when it loads, before ffmpeg runs.
const MaxEditFileBytes uint64 = 64 << 30

// FrameOverheadBytes is what the container adds to each frame, its index entries, and FileOverheadBytes what it adds
// once, its header. Both are above what the sweep's .mov and Matroska files took beyond their packets.
const (
	FrameOverheadBytes = 64
	FileOverheadBytes  = 4096
)

// FrameBytes estimates the size of one frame of the profile at width x height: the larger of the profile's floor and
// its pixels, padded to whole blocks, at the worst size per pixel, plus the codec's slack and the container's overhead.
func (c *VideoCodec) FrameBytes(p *VideoProfile, width, height int) uint64 {
	b := max(c.Block, 1)
	pixels := mulSat(uint64((width+b-1)/b*b), uint64((height+b-1)/b*b))
	return addSat(max(p.FrameFloorBytes, addSat(mulSat(pixels, p.MilliBytesPerPixel)/1000, c.FrameSlack)), FrameOverheadBytes)
}

// The 64 GiB cap compares a safety bound, not a prediction: every term is an upper bound, and the measured ones are
// multiplied by EstimateSafety.
const (
	// EstimateSafety multiplies each measured term: the picture's frame size and the compressed sound's bitrate.
	EstimateSafety = 2
	// PCMOverheadPermille is what a container adds to PCM sound, in thousandths of the samples' size.
	PCMOverheadPermille = 20
)

// EditFileBytes bounds the size of a render with an edit or archive codec from above: EstimateSafety times each frame's
// size (FrameBytes), the sound (PCM at its exact sample size plus PCMOverheadPermille, AAC and Opus at EstimateSafety
// times the most per channel the encoder wrote), and FileOverheadBytes. It saturates instead of overflowing, and the
// loader refuses a project whose bound passes MaxEditFileBytes.
func EditFileBytes(c *VideoCodec, p *VideoProfile, ac *AudioCodec, width, height, frames, soundFrames, fps, rate int) uint64 {
	picture := mulSat(mulSat(c.FrameBytes(p, width, height), uint64(frames)), EstimateSafety)
	total := addSat(picture, FileOverheadBytes)
	if fps <= 0 {
		return total
	}
	var perSecond uint64
	if ac.Lossless() {
		samples := mulSat(uint64(rate), uint64(MixChannels*ac.SampleBytes))
		perSecond = addSat(samples, samples*PCMOverheadPermille/1000)
	} else {
		perSecond = uint64(ac.MaxKbpsPerChannel) * 1000 / 8 * MixChannels * EstimateSafety
	}
	return addSat(total, mulSat(uint64(soundFrames), perSecond)/uint64(fps))
}

func mulSat(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	if hi != 0 {
		return math.MaxUint64
	}
	return lo
}

func addSat(a, b uint64) uint64 {
	if a+b < a {
		return math.MaxUint64
	}
	return a + b
}

// MixLayout is the channel layout of every mix dalcy renders, and MixChannels its channel count.
const (
	MixLayout   = "stereo"
	MixChannels = 2
)

// AudioCodec describes one audio encoder.
type AudioCodec struct {
	Name, Encoder, ProbeName string
	// DefaultBitrate is the bitrate used when the project names none.
	DefaultBitrate string
	// Rates lists the project `audio_rate` values the encoder writes as they are, checked with the pinned FFmpeg. The
	// encoder fails at another rate, or writes a file of another rate, so the loader refuses it.
	Rates []int
	// Layouts lists the mix channel layouts the encoder writes as they are.
	Layouts []string
	// ChunkSound is the extension of the temporary sound file a `--chunks` render writes the sound to, and ChunkJoins
	// lists the containers whose parts that file joins into without encoding, each tested with the pinned FFmpeg in a real
	// chunked render. The M4A muxer writes only AAC, so the other codecs go to Matroska audio.
	ChunkSound string
	ChunkJoins []string
	// NoChunks is why a `--chunks` render refuses the codec, or empty. Such a codec has no ChunkSound or ChunkJoins.
	NoChunks string
	// MaxKbpsPerChannel is the most kilobits a second per channel the encoder wrote at any accepted rate and bitrate
	// (stereo white noise, asked for more than it writes), for a codec with a bitrate; the size bound uses it.
	MaxKbpsPerChannel int
	// SampleBytes is the size of one sample of one channel for a codec without a bitrate, and 0 for a codec with one.
	SampleBytes int
}

// Lossless reports whether the codec has no bitrate: PCM writes every sample at a fixed size.
func (c *AudioCodec) Lossless() bool { return c.SampleBytes > 0 }

// AudioFormat is the sample rate and channel layout an encoder writes.
type AudioFormat struct {
	Rate     int
	Layout   string
	Channels int
}

// Output returns what the codec writes for a mix at rate, or an error when the table does not allow the rate or the
// mix layout. The loader, the encoder arguments and the format check all call it, so a project that loads renders a
// file whose format the check accepts.
func (c *AudioCodec) Output(rate int) (AudioFormat, error) {
	if !slices.Contains(c.Rates, rate) {
		return AudioFormat{}, fmt.Errorf("%s takes only the sample rates %s, not %d", c.Name, joinInts(c.Rates), rate)
	}
	if !slices.Contains(c.Layouts, MixLayout) {
		return AudioFormat{}, fmt.Errorf("%s does not take a %s mix", c.Name, MixLayout)
	}
	return AudioFormat{Rate: rate, Layout: MixLayout, Channels: MixChannels}, nil
}

// opusNoChunks is why a --chunks render refuses Opus sound, measured with a 5 s, 48 kHz project: the joined file
// decoded to 240,624 samples against 240,000 from a full render, different from the first sample, through a temporary
// .mka sound file, and 648 extra samples through a temporary .mp4 one.
const opusNoChunks = "its sound is not shown to join exactly: a joined 5 s render decoded to 624 more samples than a full render, differing from the first"

// AudioCodecsAt names the audio codecs that take a mix at rate.
func AudioCodecsAt(rate int) []string {
	var names []string
	for _, c := range AudioCodecs {
		if _, err := c.Output(rate); err == nil {
			names = append(names, c.Name)
		}
	}
	return names
}

// AudioCodecs lists the audio codecs by project name. FFmpeg's AAC encoder takes the MPEG-4 rates; 7350 is below the
// lowest `audio_rate`. An Opus file always plays at 48000 Hz whatever rate it was encoded from, so Opus takes only
// 48000.
var AudioCodecs = []AudioCodec{
	{Name: "aac", Encoder: "aac", ProbeName: "aac", DefaultBitrate: "192k", MaxKbpsPerChannel: 525, ChunkSound: ".m4a", ChunkJoins: []string{"mp4", "mov"},
		Rates:   []int{8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000, 64000, 88200, 96000},
		Layouts: []string{MixLayout}},
	{Name: "opus", Encoder: "libopus", ProbeName: "opus", DefaultBitrate: "128k", MaxKbpsPerChannel: 224, Rates: []int{48000}, NoChunks: opusNoChunks,
		Layouts: []string{MixLayout}},
	{Name: "pcm16", Encoder: "pcm_s16le", ProbeName: "pcm_s16le", Rates: pcmRates, Layouts: []string{MixLayout}, SampleBytes: 2, ChunkSound: ".mka", ChunkJoins: pcmJoins},
	{Name: "pcm24", Encoder: "pcm_s24le", ProbeName: "pcm_s24le", Rates: pcmRates, Layouts: []string{MixLayout}, SampleBytes: 3, ChunkSound: ".mka", ChunkJoins: pcmJoins},
	{Name: "pcm32f", Encoder: "pcm_f32le", ProbeName: "pcm_f32le", Rates: pcmRates, Layouts: []string{MixLayout}, SampleBytes: 4, ChunkSound: ".mka", ChunkJoins: pcmJoins},
}

var pcmJoins = []string{"mov"}

// pcmRates are the sample rates tested with every PCM codec in a .mov file.
var pcmRates = []int{8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000, 64000, 88200, 96000, 176400, 192000}

func joinInts(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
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
	// NoChunks says why `--chunks` cannot write the container, measured with the pinned FFmpeg; empty when it can.
	NoChunks string
}

// Containers lists the output file types.
var Containers = []Container{
	{Ext: "mp4", Formats: "mov,mp4,m4a,3gp,3g2,mj2", Video: []string{"h264", "h265", "av1", "vp9"}, Audio: []string{"aac", "opus"}, FastStart: true},
	{Ext: "mkv", Formats: "matroska,webm", Video: []string{"h264", "h265", "av1", "vp9", "ffv1"},
		Audio: []string{"aac", "opus", "pcm16", "pcm24", "pcm32f"}, NoChunks: matroskaNoChunks},
	{Ext: "webm", Formats: "matroska,webm", Video: []string{"av1", "vp9"}, Audio: []string{"opus"}, NoChunks: matroskaNoChunks},
	{Ext: "mov", Formats: "mov,mp4,m4a,3gp,3g2,mj2", Video: []string{"h264", "prores", "dnxhr"},
		Audio: []string{"aac", "pcm16", "pcm24", "pcm32f"}, FastStart: true},
}

// matroskaNoChunks is why `--chunks` refuses Matroska: with every sound codec, the joined file reported a length of 0 s,
// so the check of the join refused it after every part was rendered.
const matroskaNoChunks = "a joined Matroska file reports no length, so the join cannot be checked (measured with every sound codec)"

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

// ChunkRefusal returns why a `--chunks` render of the codecs into a file of the container's extension cannot join its
// parts, or nil. The picture parts are MPEG-TS and the sound is one file of its own, so both codecs must join. A file
// name that is none of the containers keeps working for the default codecs.
func ChunkRefusal(vc *VideoCodec, ac *AudioCodec, container string) error {
	if !vc.ChunkJoin {
		return fmt.Errorf("%s cannot be joined from MPEG-TS parts; render in one pass or use %s", vc.Name,
			strings.Join(JoinableVideoCodecs(), " or "))
	}
	if ac.NoChunks != "" {
		var others []string
		for _, o := range AudioCodecs {
			if slices.Contains(o.ChunkJoins, container) {
				others = append(others, o.Name)
			}
		}
		if len(others) == 0 { // the container joins no sound, such as Matroska
			return fmt.Errorf("--chunks cannot join %s sound: %s; render in one pass", ac.Name, ac.NoChunks)
		}
		return fmt.Errorf("--chunks cannot join %s sound: %s; render in one pass or use %s sound", ac.Name, ac.NoChunks,
			strings.Join(others, " or "))
	}
	c, known := LookupContainer(container)
	if known && c.NoChunks != "" {
		return fmt.Errorf("--chunks cannot write a .%s file: %s; render in one pass or use .%s", c.Ext, c.NoChunks,
			strings.Join(ac.ChunkJoins, " or ."))
	}
	if known && !slices.Contains(ac.ChunkJoins, container) {
		return fmt.Errorf("%s sound cannot be joined into a .%s file from the temporary %s sound file; render in one pass or use .%s",
			ac.Name, container, ac.ChunkSound, strings.Join(ac.ChunkJoins, " or ."))
	}
	return nil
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
