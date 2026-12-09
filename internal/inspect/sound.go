package inspect

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
)

// The limits of a sound picture. The picture sizes are constants, so what a run allocates does not depend on the
// sound or on the project's picture size; the span and the end time bound the work.
const (
	// SoundSpanMin and SoundSpanMax bound the length of the span, in seconds.
	SoundSpanMin = 0.5
	SoundSpanMax = 120.0
	// SoundEndMax is the latest end of the span, in seconds. The mix is decoded from its start to the end of the span.
	SoundEndMax = 3600.0
	// SoundTopMin, SoundTopMax and SoundTopDefault bound the highest frequency of the spectrum, in Hz.
	SoundTopMin, SoundTopMax, SoundTopDefault = 1000, 24000, 8000
	// SoundSilentDB is the peak level, in dBFS, at or under which a channel is reported as silent, not measured.
	SoundSilentDB = -90.0
	// SoundWaveSize is the size of the waveform picture, with every channel in its own band, and SoundSpectrumSize
	// the size of the plot of the spectrum before its axes are added.
	SoundWaveSize, SoundSpectrumSize = "1200x240", "1200x512"
)

// SoundRequest is the span of sound to draw, in seconds on the clock whose zero is the sound's first sample, the
// highest frequency of its spectrum and the sample rate of the sound.
type SoundRequest struct {
	From, To  float64
	Top, Rate int
}

// Window is the span as whole samples: each time is multiplied by the rate and rounded to the nearest sample, halves
// up. Check and the trim in Sound both use these numbers, so a span that is accepted is the span that is drawn.
func (r SoundRequest) Window() (int64, int64) {
	return r.samples(r.From), r.samples(r.To)
}

func (r SoundRequest) samples(seconds float64) int64 { return SoundSamples(seconds, r.Rate) }

// SoundSamples is the one rounding rule: a time in seconds as the nearest whole sample at rate, halves up.
func SoundSamples(seconds float64, rate int) int64 {
	return int64(math.Floor(seconds*float64(rate) + 0.5))
}

// Check refuses a request that is out of bounds, before anything is run. length is the number of samples there are.
func (r SoundRequest) Check(length int64) error {
	start, end := r.Window()
	switch {
	case r.From < 0 || end-start < r.samples(SoundSpanMin) || end-start > r.samples(SoundSpanMax):
		return fmt.Errorf("the span %gs-%gs must be %g to %g seconds long", r.From, r.To, SoundSpanMin, SoundSpanMax)
	case end > r.samples(SoundEndMax):
		return fmt.Errorf("the span ends at %gs; it must end by %gs", r.To, SoundEndMax)
	case end > length:
		return fmt.Errorf("the span ends at %gs but the sound lasts %.3fs", r.To, float64(length)/float64(r.Rate))
	case r.Top < SoundTopMin || r.Top > SoundTopMax:
		return fmt.Errorf("--top %d Hz must be %d to %d", r.Top, SoundTopMin, SoundTopMax)
	}
	return nil
}

// Sound plans one run that draws a waveform and a spectrum of the span and measures its levels. The sound is on the
// pad src, which is produced by graph (empty for a pad of an input file such as [0:a:0]) after args' inputs.
func Sound(args []string, graph, src string, r SoundRequest, graphFile, wave, spectrum string) *compile.Plan {
	if graph != "" {
		graph += ";\n"
	}
	start, end := r.Window()
	graph += fmt.Sprintf("[%s]atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS,asplit=3[w][s][m];\n"+
		"[w]showwavespic=s=%s:split_channels=1:filter=peak[wave];\n"+
		"[s]aresample=%d,showspectrumpic=s=%s:legend=1[spec];\n"+
		"[m]astats=measure_perchannel=Peak_level+RMS_level:measure_overall=none[levels]",
		src, start, end, SoundWaveSize, 2*r.Top, SoundSpectrumSize)
	args = append(args, "-/filter_complex", graphFile)
	out := compile.FileArg(wave)
	for _, o := range [][2]string{{"[wave]", out}, {"[spec]", compile.FileArg(spectrum)}} {
		args = append(args, "-map", o[0], "-frames:v", "1", "-update", "1", o[1])
	}
	args = append(args, "-map", "[levels]", "-f", "null", "-")
	return &compile.Plan{Graph: graph, Args: args, Output: out}
}

// ChannelLevel is the level of one channel over the span in dBFS (decibels under digital full scale). A level is nil
// when the channel is silent, so that it is not measured.
type ChannelLevel struct {
	Channel int      `json:"channel"`
	Peak    *float64 `json:"peak_dbfs"`
	RMS     *float64 `json:"rms_dbfs"`
}

var (
	soundChannelRe = regexp.MustCompile(`Channel: (\d+)`)
	soundPeakRe    = regexp.MustCompile(`Peak level dB: (\S+)`)
	soundRMSRe     = regexp.MustCompile(`RMS level dB: (\S+)`)
)

// ParseSound reads the per-channel levels that astats printed in the log of a run of Sound.
func ParseSound(log string) []ChannelLevel {
	var out []ChannelLevel
	for line := range strings.SplitSeq(log, "\n") {
		if m := soundChannelRe.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			out = append(out, ChannelLevel{Channel: n})
			continue
		}
		if len(out) == 0 {
			continue
		}
		last := &out[len(out)-1]
		if m := soundPeakRe.FindStringSubmatch(line); m != nil {
			last.Peak = level(m[1])
		} else if m := soundRMSRe.FindStringSubmatch(line); m != nil {
			last.RMS = level(m[1])
		}
	}
	for i := range out {
		if out[i].Peak == nil {
			out[i].RMS = nil
		}
	}
	return out
}

// level returns the dBFS value in s rounded to 0.1, or nil for silence: a value at or under SoundSilentDB, which
// includes minus infinity, or one that is not a number.
func level(s string) *float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || v <= SoundSilentDB {
		return nil
	}
	v = math.Round(v*10) / 10
	return &v
}

// SoundSummary says what was measured and what it found. measured is false when no channel was above SoundSilentDB.
func SoundSummary(source string, r SoundRequest, levels []ChannelLevel) (string, bool) {
	where := fmt.Sprintf("%gs-%gs of %s", r.From, r.To, source)
	var parts []string
	for _, c := range levels {
		switch {
		case c.Peak == nil:
			parts = append(parts, fmt.Sprintf("channel %d is silent, not measured", c.Channel))
		case c.RMS == nil:
			parts = append(parts, fmt.Sprintf("channel %d peak %.1f dBFS, RMS under %g dBFS", c.Channel, *c.Peak, SoundSilentDB))
		default:
			parts = append(parts, fmt.Sprintf("channel %d peak %.1f dBFS, RMS %.1f dBFS", c.Channel, *c.Peak, *c.RMS))
		}
	}
	measured := false
	for _, c := range levels {
		measured = measured || c.Peak != nil
	}
	if !measured {
		return fmt.Sprintf("not measured: the span %s is silent (peak at or under %g dBFS in every channel)", where, SoundSilentDB), false
	}
	return fmt.Sprintf("measured over %s, %d channels, levels in dBFS (0 is digital full scale): %s", where, len(levels),
		strings.Join(parts, "; ")), true
}
