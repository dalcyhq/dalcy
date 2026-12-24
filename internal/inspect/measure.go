package inspect

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

const (
	// RangeSeconds is the shortest silence or black picture that is reported.
	RangeSeconds = 0.5
	silenceLevel = "-50dB"
	cutThreshold = 10 // scdet score of a cut, ffmpeg's default
	// lumaParts is how many signalstats share the frames. One takes most of the time of a decode, and each output of
	// ffmpeg filters in its own thread. More than 4 were no faster on 16 cores.
	lumaParts = 4
)

// Span is a range of a file in seconds.
type Span struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

// Loudness is the EBU R128 measurement of the whole sound.
type Loudness struct {
	Integrated float64 `json:"integrated_lufs"`
	TruePeak   float64 `json:"true_peak_db"`
}

// Measurement is what one decode of a file shows. Frames, Duration and AudioDuration count decoded media, so a file
// cut short after it was written measures short.
type Measurement struct {
	Duration      float64   `json:"duration_s"`
	Frames        int       `json:"frames"`
	Size          string    `json:"size"`
	FPS           float64   `json:"fps"`
	VideoCodec    string    `json:"video_codec"`
	VideoTag      string    `json:"video_tag,omitempty"`
	PixFmt        string    `json:"pix_fmt,omitempty"`
	Profile       string    `json:"profile,omitempty"`
	Container     string    `json:"container,omitempty"`
	AudioCodec    string    `json:"audio_codec,omitempty"`
	SampleRate    int       `json:"sample_rate,omitempty"`
	Channels      int       `json:"channels,omitempty"`
	AudioDuration float64   `json:"audio_duration_s"`
	Loudness      *Loudness `json:"loudness,omitempty"`
	Silence       []Span    `json:"silence"`
	Black         []Span    `json:"black"`
	Cuts          []float64 `json:"cuts"`
	LumaPerSecond []float64 `json:"luma_per_s"`
	// AudioPlayed is the sound's length by its timestamps, which players follow (see ffmpeg.AudioStream.Played). It
	// is zero when the file does not give it.
	AudioPlayed float64 `json:"audio_played_s,omitempty"`
}

// Measure decodes the file once and measures it. file must be absolute and info must describe it. The ffmpeg log
// and the per-frame values are written into workDir.
func Measure(ctx context.Context, tools *ffmpeg.Tools, file string, info *ffmpeg.MediaInfo, workDir string) (*Measurement, error) {
	v := info.Video
	if v == nil {
		return nil, fmt.Errorf("%s has no picture", file)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return nil, err
	}
	const logName = "measure.log"
	null := []string{"-fps_mode", "passthrough", "-f", "null", "-"}
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-y", "-i", file,
		// blackdetect ends a span at the start of the next frame that is not black, and a span still open at the end
		// of the file at the start of the last frame. The white frame added for it makes a black tail count that last
		// frame; it is added after the filter that compares frames.
		"-map", "0:v:0", "-vf", fmt.Sprintf("setpts=PTS-STARTPTS,scdet=threshold=%d,tpad=stop=1:color=white,blackdetect=d=%g",
			cutThreshold, RangeSeconds)}
	args = append(args, null...)
	frames := make([]string, lumaParts)
	for i := range frames {
		name := fmt.Sprintf("measure.frames-%d.txt", i)
		frames[i] = filepath.Join(workDir, name)
		args = append(args, "-map", "0:v:0", "-vf", fmt.Sprintf("setpts=PTS-STARTPTS,select='eq(mod(n,%d),%d)',signalstats,"+
			"metadata=mode=print:key=lavfi.signalstats.YAVG:file=%s", lumaParts, i, name))
		args = append(args, null...)
	}
	if info.Audio != nil {
		args = append(args, "-map", "0:a:0", "-af", fmt.Sprintf("silencedetect=n=%s:d=%g,"+
			"astats=measure_perchannel=none:measure_overall=Number_of_samples,ebur128=peak=true:framelog=verbose",
			silenceLevel, RangeSeconds))
		args = append(args, null...)
	}
	logPath := filepath.Join(workDir, logName)
	if err := tools.Run(ctx, workDir, args, logPath, nil); err != nil {
		return nil, err
	}

	m := &Measurement{
		Size: fmt.Sprintf("%dx%d", v.Width, v.Height), FPS: v.FrameRate(), VideoCodec: v.Codec, VideoTag: v.Tag, PixFmt: v.PixFmt, Profile: v.Profile, Container: info.Format,
		Silence: []Span{}, Black: []Span{}, Cuts: []float64{}, LumaPerSecond: []float64{},
	}
	if a := info.Audio; a != nil {
		m.AudioCodec, m.SampleRate, m.Channels, m.AudioPlayed = a.Codec, a.SampleRate, a.Channels, a.Played
	}
	if err := m.readFrames(frames); err != nil {
		return nil, err
	}
	if err := m.readLog(logPath); err != nil {
		return nil, err
	}
	return m, nil
}

// frameFile reads the `frame:N pts:P pts_time:T` and `key=value` line pairs of a metadata filter, one frame at a time.
type frameFile struct {
	f    *os.File
	sc   *bufio.Scanner
	at   float64 // time of the frame that next returns
	more bool    // whether there is such a frame
}

func openFrameFile(name string) (*frameFile, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	r := &frameFile{f: f, sc: bufio.NewScanner(f)}
	r.next()
	return r, nil
}

// next returns the time and the luma of the next frame. The luma is NaN if the filter printed none.
func (r *frameFile) next() (at, luma float64) {
	at, luma = r.at, math.NaN()
	r.more = false
	for r.sc.Scan() {
		if _, t, ok := strings.Cut(r.sc.Text(), "pts_time:"); ok {
			r.at, r.more = number(t), true
			break
		}
		if _, value, ok := strings.Cut(r.sc.Text(), "YAVG="); ok {
			luma = number(value)
		}
	}
	return at, luma
}

// readFrames reads the files side by side, since they hold the frames in turn: frame n is in file n modulo their number.
func (m *Measurement) readFrames(names []string) error {
	files := make([]*frameFile, len(names))
	for i, name := range names {
		f, err := openFrameFile(name)
		if err != nil {
			return err
		}
		defer func() { _ = f.f.Close() }()
		files[i] = f
	}
	var at, luma float64
	var sums []float64
	var counts []int
	for files[m.Frames%len(files)].more {
		at, luma = files[m.Frames%len(files)].next()
		m.Frames++
		if math.IsNaN(luma) {
			continue
		}
		second := max(0, int(at))
		for len(sums) <= second {
			sums, counts = append(sums, 0), append(counts, 0)
		}
		sums[second] += luma
		counts[second]++
	}
	for i, f := range files {
		if err := f.sc.Err(); err != nil {
			return fmt.Errorf("failed to read %s: %w", names[i], err)
		}
		if f.more {
			return fmt.Errorf("the measured frames are incomplete: %s has more frames than the others", names[i])
		}
	}
	if m.Frames > 0 && m.FPS > 0 {
		m.Duration = at + 1/m.FPS
	}
	for i := range sums {
		m.LumaPerSecond = append(m.LumaPerSecond, math.Round(sums[i]/float64(max(1, counts[i]))*10)/10)
	}
	return nil
}

var (
	silenceStartRe = regexp.MustCompile(`silence_start: (\S+)`)
	silenceEndRe   = regexp.MustCompile(`silence_end: (\S+)`)
	blackRe        = regexp.MustCompile(`black_start:(\S+) black_end:(\S+)`)
	cutRe          = regexp.MustCompile(`lavfi\.scd\.time: (\S+)`)
	samplesRe      = regexp.MustCompile(`Number of samples: (\d+)`)
	integratedRe   = regexp.MustCompile(`^\s+I:\s+(\S+) LUFS$`)
	truePeakRe     = regexp.MustCompile(`^\s+Peak:\s+(\S+) dBFS$`)
)

// readLog collects what the detection filters print.
func (m *Measurement) readLog(file string) error {
	silentFrom := math.NaN()
	err := eachLine(file, func(line string) {
		switch {
		case silenceStartRe.MatchString(line):
			silentFrom = max(0, number(silenceStartRe.FindStringSubmatch(line)[1]))
		case silenceEndRe.MatchString(line):
			m.Silence = append(m.Silence, Span{From: silentFrom, To: number(silenceEndRe.FindStringSubmatch(line)[1])})
			silentFrom = math.NaN()
		case blackRe.MatchString(line):
			g := blackRe.FindStringSubmatch(line)
			m.Black = append(m.Black, Span{From: number(g[1]), To: number(g[2])})
		case cutRe.MatchString(line):
			m.Cuts = append(m.Cuts, number(cutRe.FindStringSubmatch(line)[1]))
		case samplesRe.MatchString(line) && m.SampleRate > 0:
			m.AudioDuration = number(samplesRe.FindStringSubmatch(line)[1]) / float64(m.SampleRate)
		case integratedRe.MatchString(line):
			m.loudness().Integrated = number(integratedRe.FindStringSubmatch(line)[1])
		case truePeakRe.MatchString(line):
			m.loudness().TruePeak = number(truePeakRe.FindStringSubmatch(line)[1])
		}
	})
	if !math.IsNaN(silentFrom) {
		m.Silence = append(m.Silence, Span{From: silentFrom, To: m.AudioDuration})
	}
	return err
}

func (m *Measurement) loudness() *Loudness {
	if m.Loudness == nil {
		m.Loudness = &Loudness{}
	}
	return m.Loudness
}

// number parses a value ffmpeg printed. Levels of pure silence print as -inf, which JSON cannot hold; they are
// reported as -120.
func number(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return -120
	}
	return f
}

func eachLine(file string, fn func(string)) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fn(sc.Text())
	}
	return sc.Err()
}
