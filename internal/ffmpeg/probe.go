package ffmpeg

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// MediaInfo describes one media file as ffprobe reports it.
type MediaInfo struct {
	Path string `json:"path"`
	// Format is ffprobe's format_name, such as `mov,mp4,m4a,3gp,3g2,mj2` or `matroska,webm`.
	Format string `json:"format,omitempty"`
	// Duration is the container duration in seconds.
	Duration float64 `json:"duration_s"`
	// StartTime is the earliest timestamp in the container, in seconds.
	StartTime float64      `json:"start_s,omitempty"`
	Video     *VideoStream `json:"video,omitempty"`
	Audio     *AudioStream `json:"audio,omitempty"`
}

// VideoStream describes the first video stream of a file.
type VideoStream struct {
	Codec string `json:"codec"`
	// Tag is the codec tag string, such as `hvc1` or `hev1`.
	Tag    string `json:"tag,omitempty"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// Rotation is the display rotation in degrees from the stream's display matrix, as ffprobe reports it (90, -90,
	// 180), or 0 when the stream has none. Width and Height are the stored picture; DisplaySize gives the shown one.
	Rotation int    `json:"rotation,omitempty"`
	SAR      string `json:"sample_aspect_ratio,omitempty"`
	// RateNum/RateDen is the stream's frame rate (r_frame_rate).
	RateNum int `json:"rate_num"`
	RateDen int `json:"rate_den"`
	// ConstantRate is set when ffprobe's average frame rate equals r_frame_rate, which a file of varying rate does
	// not have.
	ConstantRate bool `json:"constant_rate,omitempty"`
	// Frames is the frame count stored in the container, or 0 when the container does not record one.
	Frames int `json:"frames,omitempty"`
	// Duration is the stream's own duration in seconds. Probe measures it from the packets when the file records
	// neither it nor a frame count, and leaves it 0 when the packets carry no times.
	Duration float64 `json:"duration_s"`
	// Ticks is the length Probe measured from the packets, in units of TickNum/TickDen seconds; it is 0 when the
	// file records the length itself. Frame counts are taken from it, because they must not pass through floating
	// point: 0.04 to 0.14 s is a little under 0.1 s there.
	Ticks   int64 `json:"ticks,omitempty"`
	TickNum int64 `json:"tick_num,omitempty"`
	TickDen int64 `json:"tick_den,omitempty"`
	// StartTime is the timestamp of the first frame, in seconds.
	StartTime float64 `json:"start_s,omitempty"`
	// FirstPTS is the timestamp of the first decoded frame in time base ticks, as ffprobe reads it from the first
	// frame alone. FirstPTSKnown is false when ffprobe gave none.
	FirstPTS      int64 `json:"first_pts,omitempty"`
	FirstPTSKnown bool  `json:"first_pts_known,omitempty"`
	// PixFmt is the pixel format, such as yuv420p.
	PixFmt string `json:"pix_fmt,omitempty"`
	// Profile is the codec profile ffprobe reports, such as `HQ`; it is empty when ffprobe reports none or `unknown`.
	Profile string `json:"profile,omitempty"`
	// ColorSpace and ColorRange are the matrix and range the stream says it is coded in, as ffprobe names them (`bt709`,
	// `smpte170m`, `tv`, `pc`), or empty when it says nothing.
	ColorSpace string `json:"color_space,omitempty"`
	ColorRange string `json:"color_range,omitempty"`
	// ChromaLocation is where the stream puts its chroma samples, as ffprobe names it (`left`, `center`, `topleft`), or
	// empty when it says nothing.
	ChromaLocation string `json:"chroma_location,omitempty"`
	// AlphaMode reports the stream tag that WebM sets when the picture has alpha stored beside a yuv420p stream.
	AlphaMode bool `json:"alpha_mode,omitempty"`
}

// HasAlpha reports whether the picture has an alpha channel: in its pixel format, or by the stream's alpha_mode tag.
func (v *VideoStream) HasAlpha() bool {
	f := v.PixFmt
	return v.AlphaMode || strings.HasPrefix(f, "yuva") || strings.HasPrefix(f, "gbrap") || strings.HasPrefix(f, "ya") ||
		strings.HasPrefix(f, "argb") || strings.HasPrefix(f, "abgr") || strings.HasPrefix(f, "rgba") ||
		strings.HasPrefix(f, "bgra") || strings.HasPrefix(f, "pal8")
}

// AudioStream describes the first audio stream of a file.
type AudioStream struct {
	Codec      string  `json:"codec"`
	SampleRate int     `json:"sample_rate"`
	Channels   int     `json:"channels"`
	Layout     string  `json:"channel_layout,omitempty"`
	Duration   float64 `json:"duration_s"`
	// StartTime is the time of the first sample, on the same clock as MediaInfo.StartTime.
	StartTime float64 `json:"start_time"`
	// Played is the stream's own length by its timestamps: its duration, or for Matroska its DURATION tag. It is zero
	// when the file gives neither; Duration then falls back to the container's length, which the picture may set.
	Played float64 `json:"played_s,omitempty"`
}

// DisplaySize returns the picture's width and height as it is shown: Width and Height swapped when Rotation is a
// quarter or three-quarter turn, as phones store portrait video.
func (v *VideoStream) DisplaySize() (int, int) {
	if v.Rotation%90 == 0 && (v.Rotation/90)%2 != 0 {
		return v.Height, v.Width
	}
	return v.Width, v.Height
}

// FrameRate returns the video frame rate in frames per second.
func (v *VideoStream) FrameRate() float64 {
	if v.RateDen == 0 {
		return 0
	}
	return float64(v.RateNum) / float64(v.RateDen)
}

// Seconds returns the length of the video stream: the stored frame count divided by the frame rate when both are
// known, otherwise the stream duration. It is zero when neither is known; the container duration is no substitute,
// because it also covers sound that runs past the picture.
func (v *VideoStream) Seconds() float64 {
	if v.Frames > 0 && v.RateNum > 0 && v.RateDen > 0 {
		return float64(v.Frames) * float64(v.RateDen) / float64(v.RateNum)
	}
	return v.Duration
}

// FramesAt returns how many frames the video stream gives after conversion to fps frames per second.
// A half frame counts, as it does for ffmpeg's fps filter.
func (v *VideoStream) FramesAt(fps int) int {
	switch {
	case v.Frames > 0 && v.RateNum > 0 && v.RateDen > 0:
		return roundRatio(int64(v.Frames)*int64(v.RateDen)*int64(fps), int64(v.RateNum))
	case v.Ticks > 0 && v.TickDen > 0:
		return roundRatio(v.Ticks*v.TickNum*int64(fps), v.TickDen)
	}
	return int(math.Round(v.Seconds() * float64(fps)))
}

// roundRatio returns a/b rounded to the nearest whole number, halves up, for a >= 0 and b > 0.
func roundRatio(a, b int64) int {
	return int((2*a + b) / (2 * b))
}

// cacheVersion changes when Probe describes a file differently, so that older cache entries are not used.
const cacheVersion = 14

// Prober reads media files with ffprobe and keeps the results in an optional cache directory, keyed by absolute
// path and FileStamp. It does not cache a file whose stamp is not Identified.
type Prober struct {
	tools    *Tools
	cacheDir string
}

// NewProber returns a Prober that runs tools.FFprobe. tools must not be nil. An empty cacheDir disables caching.
func NewProber(tools *Tools, cacheDir string) *Prober {
	return &Prober{tools: tools, cacheDir: cacheDir}
}

// Probe returns the description of the file at path.
func (p *Prober) Probe(ctx context.Context, path string) (*MediaInfo, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	cacheFile := p.cachePath(path, st)
	if cacheFile != "" {
		if info, ok := readCache(cacheFile); ok {
			return info, nil
		}
	}

	arg := fileArg(path) // not an option or a protocol; the packet scan reads it too
	out, err := Output(exec.CommandContext(ctx, p.tools.FFprobe, "-v", "error", "-of", "json",
		"-show_format", "-show_streams", arg))
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("ffprobe %s: %s", path, strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("failed to run ffprobe on %s: %w", path, err)
	}
	info, err := parseProbe(path, out)
	if err != nil {
		return nil, err
	}
	if v := info.Video; v != nil {
		v.FirstPTS, v.FirstPTSKnown = p.firstFramePTS(ctx, arg, "")
	}
	if v := info.Video; v != nil && v.Seconds() <= 0 {
		if err := p.scanPicture(ctx, arg, v); err != nil {
			return nil, err
		}
	}
	if cacheFile != "" {
		writeCache(cacheFile, info)
	}
	return info, nil
}

func fileArg(path string) string {
	if !filepath.IsAbs(path) && (strings.HasPrefix(path, "-") || strings.Contains(path, ":")) {
		return "." + string(filepath.Separator) + path
	}
	return path
}

// FramePTS returns the timestamp in time base ticks of the first picture frame that ffmpeg decodes after seeking to at
// seconds, with the timestamps left as the file has them. ffprobe cannot say: it starts its output at the keyframe
// before the seek point.
func (p *Prober) FramePTS(ctx context.Context, path string, at float64) (int64, bool) {
	out, err := NullOutput(exec.CommandContext(ctx, p.tools.FFmpeg, "-hide_banner", "-nostdin", "-copyts",
		"-ss", strconv.FormatFloat(at, 'f', 6, 64), "-i", fileArg(path), "-map", "0:v:0", "-frames:v", "1",
		"-vf", "showinfo", "-f", "null", "-"))
	if err != nil {
		return 0, false
	}
	_, rest, ok := strings.Cut(string(out), " pts:")
	if !ok {
		return 0, false
	}
	pts, err := strconv.ParseInt(strings.Fields(rest)[0], 10, 64)
	return pts, err == nil
}

func (p *Prober) firstFramePTS(ctx context.Context, path, at string) (int64, bool) {
	out, err := Output(exec.CommandContext(ctx, p.tools.FFprobe, "-v", "error", "-select_streams", "v:0",
		"-read_intervals", at+"%+#1", "-show_entries", "frame=pts", "-of", "csv=p=0", path))
	if err != nil {
		return 0, false
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	pts, err := strconv.ParseInt(strings.TrimRight(line, ","), 10, 64)
	return pts, err == nil
}

// scanPicture measures a picture whose length the file does not record, as is usual for Matroska and WebM: from
// the first packet's time to the end of the last. It reads the whole file but decodes nothing. It leaves v alone
// when the packets carry no times or the stream has no time base.
func (p *Prober) scanPicture(ctx context.Context, path string, v *VideoStream) error {
	if v.TickNum <= 0 || v.TickDen <= 0 {
		return nil
	}
	cmd := exec.CommandContext(ctx, p.tools.FFprobe, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "packet=pts,dts,duration", "-of", "compact=p=0", path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to open ffprobe output: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	proc, err := Start(cmd)
	if err != nil {
		return fmt.Errorf("failed to run ffprobe on %s: %w", path, err)
	}
	// A packet without a duration lasts one frame at the stream's rate.
	var frame int64
	if v.RateNum > 0 {
		frame = int64(v.RateDen) * v.TickDen / (int64(v.RateNum) * v.TickNum)
	}
	ticks := packetExtent(stdout, frame)
	if err := proc.Wait(); err != nil {
		return fmt.Errorf("ffprobe %s: %s", path, strings.TrimSpace(stderr.String()))
	}
	v.Ticks = ticks
	v.Duration = float64(ticks*v.TickNum) / float64(v.TickDen)
	return nil
}

// packetExtent reads `key=value|...` packet lines and returns the ticks from the earliest start to the latest end.
// Packets are not in time order when the stream reorders frames.
func packetExtent(r io.Reader, frame int64) int64 {
	var first, last int64
	seen := false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		values := map[string]int64{}
		for field := range strings.SplitSeq(sc.Text(), "|") {
			key, value, _ := strings.Cut(field, "=")
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				values[key] = n
			}
		}
		start, ok := values["pts"]
		if !ok {
			start, ok = values["dts"]
		}
		if !ok {
			continue
		}
		length, ok := values["duration"]
		if !ok {
			length = frame
		}
		if !seen {
			first, last, seen = start, start+length, true
			continue
		}
		first, last = min(first, start), max(last, start+length)
	}
	// Drain what a failed scan left, so that ffprobe can exit.
	_, _ = io.Copy(io.Discard, r)
	return max(0, last-first)
}

func (p *Prober) cachePath(path string, st os.FileInfo) string {
	if p.cacheDir == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	s := Stamp(st)
	if !s.Identified() {
		return ""
	}
	h := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s\x00%+v", cacheVersion, abs, s))
	return filepath.Join(p.cacheDir, hex.EncodeToString(h[:16])+".json")
}

func readCache(file string) (*MediaInfo, bool) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	var info MediaInfo
	if err := json.Unmarshal(b, &info); err != nil {
		return nil, false
	}
	return &info, true
}

// writeCache stores info; a failure only costs a later re-probe, so it is ignored.
func writeCache(file string, info *MediaInfo) {
	b, err := json.Marshal(info)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, file)
}

type probeOutput struct {
	Streams []struct {
		CodecType    string `json:"codec_type"`
		CodecName    string `json:"codec_name"`
		CodecTag     string `json:"codec_tag_string"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
		SAR          string `json:"sample_aspect_ratio"`
		RFrameRate   string `json:"r_frame_rate"`
		AvgFrameRate string `json:"avg_frame_rate"`
		PixFmt       string `json:"pix_fmt"`
		Profile      string `json:"profile"`
		ColorSpace   string `json:"color_space"`
		ColorRange   string `json:"color_range"`
		ChromaLoc    string `json:"chroma_location"`
		Tags         struct {
			AlphaMode string `json:"alpha_mode"`
			Duration  string `json:"DURATION"`
		} `json:"tags"`
		TimeBase    string `json:"time_base"`
		Disposition struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
		SideData []struct {
			Type     string  `json:"side_data_type"`
			Rotation float64 `json:"rotation"`
		} `json:"side_data_list"`
		NbFrames      string `json:"nb_frames"`
		Duration      string `json:"duration"`
		StartTime     string `json:"start_time"`
		SampleRate    string `json:"sample_rate"`
		Channels      int    `json:"channels"`
		ChannelLayout string `json:"channel_layout"`
	} `json:"streams"`
	Format struct {
		Name      string `json:"format_name"`
		Duration  string `json:"duration"`
		StartTime string `json:"start_time"`
	} `json:"format"`
}

func parseProbe(path string, b []byte) (*MediaInfo, error) {
	var po probeOutput
	if err := json.Unmarshal(b, &po); err != nil {
		return nil, fmt.Errorf("failed to read ffprobe output for %s: %w", path, err)
	}
	info := &MediaInfo{Path: path, Format: po.Format.Name, Duration: parseFloat(po.Format.Duration), StartTime: parseFloat(po.Format.StartTime)}
	for _, s := range po.Streams {
		switch s.CodecType {
		case "video":
			// Cover art in a sound file is not its picture.
			if info.Video != nil || s.Disposition.AttachedPic == 1 {
				continue
			}
			num, den := parseRate(s.RFrameRate)
			frames, _ := strconv.Atoi(s.NbFrames)
			avgNum, avgDen := parseRate(s.AvgFrameRate)
			info.Video = &VideoStream{
				Codec: s.CodecName, Tag: s.CodecTag, Width: s.Width, Height: s.Height, SAR: s.SAR,
				RateNum: num, RateDen: den, Frames: frames, Duration: parseFloat(s.Duration),
				StartTime: parseFloat(s.StartTime), PixFmt: s.PixFmt, Profile: unknownToEmpty(s.Profile), ColorSpace: s.ColorSpace, ColorRange: s.ColorRange, ChromaLocation: unspecifiedToEmpty(s.ChromaLoc), AlphaMode: s.Tags.AlphaMode == "1",
				ConstantRate: num > 0 && den > 0 && avgNum*den == num*avgDen,
			}
			for _, d := range s.SideData {
				if d.Type == "Display Matrix" {
					info.Video.Rotation = int(math.Round(d.Rotation))
				}
			}
			tickNum, tickDen := parseRate(s.TimeBase)
			info.Video.TickNum, info.Video.TickDen = int64(tickNum), int64(tickDen)
		case "audio":
			if info.Audio != nil {
				continue
			}
			rate, _ := strconv.Atoi(s.SampleRate)
			info.Audio = &AudioStream{
				Codec: s.CodecName, SampleRate: rate, Channels: s.Channels,
				Layout: s.ChannelLayout, Duration: parseFloat(s.Duration), StartTime: parseFloat(s.StartTime),
			}
			info.Audio.Played = cmp.Or(info.Audio.Duration, parseClock(s.Tags.Duration))
			if info.Audio.Duration == 0 {
				info.Audio.Duration = info.Duration
			}
		}
	}
	return info, nil
}

// parseClock parses a Matroska DURATION tag such as 00:00:01.093000000 into seconds, or returns 0.
func parseClock(s string) float64 {
	h, rest, ok := strings.Cut(s, ":")
	m, sec, ok2 := strings.Cut(rest, ":")
	if !ok || !ok2 {
		return 0
	}
	return parseFloat(h)*3600 + parseFloat(m)*60 + parseFloat(sec)
}

func parseFloat(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return f
}

func parseRate(s string) (int, int) {
	n, d, ok := strings.Cut(s, "/")
	if !ok {
		return 0, 0
	}
	num, err1 := strconv.Atoi(n)
	den, err2 := strconv.Atoi(d)
	if err1 != nil || err2 != nil {
		return 0, 0
	}
	return num, den
}

// unspecifiedToEmpty returns "" for the names ffprobe gives to a position the stream does not state.
func unspecifiedToEmpty(loc string) string {
	if loc == "unspecified" || loc == "unknown" {
		return ""
	}
	return loc
}

// unknownToEmpty turns ffprobe's `unknown` profile into an empty one.
func unknownToEmpty(s string) string {
	if s == "unknown" {
		return ""
	}
	return s
}
