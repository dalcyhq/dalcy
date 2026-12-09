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

// LoudnessFilter returns the loudnorm filter for the project's target. With no measurement it measures and prints;
// with one it sets the gain linearly, so that the mix keeps its dynamics, to the target.
func LoudnessFilter(tl *project.Timeline, m *Loudness) string {
	target := -16.0
	if tl.Output.Loudness != nil {
		target = *tl.Output.Loudness
	}
	f := fmt.Sprintf("loudnorm=I=%g:TP=%g:LRA=%g", target, loudnessCeiling, loudnessRange)
	if m == nil {
		return f + ":print_format=json"
	}
	return fmt.Sprintf("%s:measured_I=%g:measured_TP=%g:measured_LRA=%g:measured_thresh=%g:offset=%g:linear=true",
		f, m.Integrated, m.TruePeak, m.Range, m.Threshold, m.Offset)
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

// LinearError says why the mix cannot be brought to the project's target by a steady gain, or returns "" when it can.
// loudnorm, asked to, goes over to adjusting the level as it plays when the gain would take the true peak over
// the ceiling or the mix is wider than the loudness range it is given, and that would change the mix's dynamics.
func LinearError(tl *project.Timeline, m *Loudness) string {
	gain := *tl.Output.Loudness - m.Integrated
	switch {
	case m.TruePeak+gain > loudnessCeiling+1e-9:
		return fmt.Sprintf("the mix is %.1f LUFS with a true peak of %.1f dBTP, so a gain of %+.1f dB to reach %g LUFS "+
			"would put the peak at %.1f dBTP, over the %g dBTP limit; lower output.loudness or tame the peak",
			m.Integrated, m.TruePeak, gain, *tl.Output.Loudness, m.TruePeak+gain, loudnessCeiling)
	case m.Range > loudnessRange:
		return fmt.Sprintf("the mix has a loudness range of %.1f LU, over the %g LU that a steady gain keeps", m.Range, loudnessRange)
	}
	return ""
}

// loudnessCeiling is the true peak in dBTP, and loudnessRange the loudness range in LU, that the second pass is given.
const (
	loudnessCeiling = -1.5
	loudnessRange   = 11.0
)
