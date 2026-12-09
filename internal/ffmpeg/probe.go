package ffmpeg

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	// Duration is the container duration in seconds.
	Duration float64 `json:"duration_s"`
	// StartTime is the earliest timestamp in the container, in seconds.
	StartTime float64      `json:"start_s,omitempty"`
	Video     *VideoStream `json:"video,omitempty"`
	Audio     *AudioStream `json:"audio,omitempty"`
}

// VideoStream describes the first video stream of a file.
type VideoStream struct {
	Codec  string `json:"codec"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	// RateNum/RateDen is the stream's frame rate (r_frame_rate).
	RateNum int `json:"rate_num"`
	RateDen int `json:"rate_den"`
	// Frames is the frame count stored in the container, or 0 when the container does not record one.
	Frames int `json:"frames,omitempty"`
	// Duration is the stream's own duration in seconds, or 0 when the file does not record one.
	Duration float64 `json:"duration_s"`
	// StartTime is the timestamp of the first frame, in seconds.
	StartTime float64 `json:"start_s,omitempty"`
}

// AudioStream describes the first audio stream of a file.
type AudioStream struct {
	Codec      string  `json:"codec"`
	SampleRate int     `json:"sample_rate"`
	Channels   int     `json:"channels"`
	Layout     string  `json:"channel_layout,omitempty"`
	Duration   float64 `json:"duration_s"`
}

// FrameRate returns the video frame rate in frames per second.
func (v *VideoStream) FrameRate() float64 {
	if v.RateDen == 0 {
		return 0
	}
	return float64(v.RateNum) / float64(v.RateDen)
}

// Seconds returns the length of the video stream: the stored frame count divided by the frame rate when both are
// known, otherwise the stream duration. It is zero when the file records neither; the container duration is no
// substitute, because it also covers sound that runs past the picture.
func (v *VideoStream) Seconds() float64 {
	if v.Frames > 0 && v.RateNum > 0 && v.RateDen > 0 {
		return float64(v.Frames) * float64(v.RateDen) / float64(v.RateNum)
	}
	return v.Duration
}

// FramesAt returns how many frames the video stream gives after conversion to fps frames per second.
func (v *VideoStream) FramesAt(fps int) int {
	return int(math.Round(v.Seconds() * float64(fps)))
}

// Prober reads media files with ffprobe and keeps the results in an optional cache directory, keyed by absolute
// path, size and modification time.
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

	out, err := exec.CommandContext(ctx, p.tools.FFprobe, "-v", "error", "-of", "json",
		"-show_format", "-show_streams", path).Output()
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
	if cacheFile != "" {
		writeCache(cacheFile, info)
	}
	return info, nil
}

func (p *Prober) cachePath(path string, st os.FileInfo) string {
	if p.cacheDir == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d", abs, st.Size(), st.ModTime().UnixNano()))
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
		CodecType     string `json:"codec_type"`
		CodecName     string `json:"codec_name"`
		Width         int    `json:"width"`
		Height        int    `json:"height"`
		RFrameRate    string `json:"r_frame_rate"`
		NbFrames      string `json:"nb_frames"`
		Duration      string `json:"duration"`
		StartTime     string `json:"start_time"`
		SampleRate    string `json:"sample_rate"`
		Channels      int    `json:"channels"`
		ChannelLayout string `json:"channel_layout"`
	} `json:"streams"`
	Format struct {
		Duration  string `json:"duration"`
		StartTime string `json:"start_time"`
	} `json:"format"`
}

func parseProbe(path string, b []byte) (*MediaInfo, error) {
	var po probeOutput
	if err := json.Unmarshal(b, &po); err != nil {
		return nil, fmt.Errorf("failed to read ffprobe output for %s: %w", path, err)
	}
	info := &MediaInfo{Path: path, Duration: parseFloat(po.Format.Duration), StartTime: parseFloat(po.Format.StartTime)}
	for _, s := range po.Streams {
		switch s.CodecType {
		case "video":
			if info.Video != nil {
				continue
			}
			num, den := parseRate(s.RFrameRate)
			frames, _ := strconv.Atoi(s.NbFrames)
			info.Video = &VideoStream{
				Codec: s.CodecName, Width: s.Width, Height: s.Height,
				RateNum: num, RateDen: den, Frames: frames, Duration: parseFloat(s.Duration),
				StartTime: parseFloat(s.StartTime),
			}
		case "audio":
			if info.Audio != nil {
				continue
			}
			rate, _ := strconv.Atoi(s.SampleRate)
			info.Audio = &AudioStream{
				Codec: s.CodecName, SampleRate: rate, Channels: s.Channels,
				Layout: s.ChannelLayout, Duration: parseFloat(s.Duration),
			}
			if info.Audio.Duration == 0 {
				info.Audio.Duration = info.Duration
			}
		}
	}
	return info, nil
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
