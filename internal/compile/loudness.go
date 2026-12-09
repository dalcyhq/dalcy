package compile

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// Loudness is what loudnorm measured of the mix in its first pass.
type Loudness struct {
	Integrated, TruePeak, Range, Threshold, Offset float64
}

// LoudnessFilter returns the filter for the project's target. With no measurement it is loudnorm in measuring mode
// (its output is not used). With one it is a plain constant gain, which can raise or lower the mix and never changes
// its dynamics.
func LoudnessFilter(tl *project.Timeline, m *Loudness) string {
	target := -16.0
	if tl.Output.Loudness != nil {
		target = *tl.Output.Loudness
	}
	if m == nil {
		return fmt.Sprintf("loudnorm=I=%g:TP=%g:LRA=%g:print_format=json", target, loudnessCeiling, loudnessRange)
	}
	return fmt.Sprintf("volume=%.4fdB", target-m.Integrated)
}

// ParseLoudness reads the JSON that loudnorm prints at the end of its log. It returns nil, with no error, when the
// mix has no measurable sound (a loudness of minus infinity), which a render leaves as it is.
func ParseLoudness(log string) (*Loudness, error) {
	start := strings.LastIndex(log, "{")
	end := strings.LastIndex(log, "}")
	if start < 0 || end < start {
		return nil, fmt.Errorf("loudnorm printed no measurement")
	}
	var raw map[string]string
	if err := json.Unmarshal([]byte(log[start:end+1]), &raw); err != nil {
		return nil, fmt.Errorf("failed to read the loudnorm measurement: %w", err)
	}
	var m Loudness
	for _, f := range []struct {
		key string
		to  *float64
	}{{"input_i", &m.Integrated}, {"input_tp", &m.TruePeak}, {"input_lra", &m.Range}, {"input_thresh", &m.Threshold},
		{"target_offset", &m.Offset}} {
		v, err := strconv.ParseFloat(raw[f.key], 64)
		if err != nil {
			return nil, fmt.Errorf("loudnorm measurement has no %s", f.key)
		}
		*f.to = v
	}
	if math.IsInf(m.Integrated, 0) || math.IsNaN(m.Integrated) {
		return nil, nil
	}
	return &m, nil
}

// GainError says why a constant gain cannot bring the mix to the project's target, or returns "" when it can: the gain
// would take the true peak over the ceiling and the project has no limiter (output.limiter).
func GainError(tl *project.Timeline, m *Loudness) string {
	gain := *tl.Output.Loudness - m.Integrated
	if m.TruePeak+gain > loudnessCeiling+1e-9 {
		return fmt.Sprintf("the mix is %.1f LUFS with a true peak of %.1f dBTP, so a gain of %+.1f dB to reach %g LUFS "+
			"would put the peak at %.1f dBTP, over the %g dBTP limit; lower output.loudness, tame the peaks or set output.limiter",
			m.Integrated, m.TruePeak, gain, *tl.Output.Loudness, m.TruePeak+gain, loudnessCeiling)
	}
	return ""
}

// loudnessCeiling is the true peak in dBTP that the mix may reach after the gain, and loudnessRange the loudness range
// that the measuring pass is told (it does not affect the measurement).
const (
	loudnessCeiling = -1.5
	loudnessRange   = 11.0
)

// limiterMargin is how far under loudnessCeiling the limiter holds the mix, in dB.
const limiterMargin = 2.5

// LimiterFilter returns the limiter that holds the mix under the ceiling, after any gain. alimiter limits the
// samples it is given, and the peaks between the samples of a signal near half the sample rate can be higher, so the
// mix is raised to four times the rate for it and brought back after. The limiter's ceiling is limiterMargin dB under the true-peak
// ceiling, for the resampling's ripple and for what the AAC encoder adds (1.8 dB on a full-scale 12 kHz tone).
func LimiterFilter(tl *project.Timeline) string {
	return fmt.Sprintf("aresample=%d,alimiter=limit=%.4f:attack=5:release=50:level=0:latency=1,aresample=%d",
		4*tl.AudioRate, math.Pow(10, (loudnessCeiling-limiterMargin)/20), tl.AudioRate)
}

// Sound returns the ffmpeg input arguments and the filter chains that produce the whole sound of the timeline on the
// pad named label, as the render mixes it before output.loudness and output.limiter. tl must not be nil.
func Sound(tl *project.Timeline, label string) ([]string, string) {
	g := &graph{tl: tl}
	g.programSound(Window{To: tl.SoundFrames()}, label)
	return g.inputArgs(), g.String()
}
