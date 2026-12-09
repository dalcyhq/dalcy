package compile

import (
	"fmt"

	"github.com/dalcyhq/dalcy/internal/project"
)

// PitchFilter is rubberband set to the pitch factor and, for a speed that keeps its pitch, the tempo.
func PitchFilter(tempo, factor float64) string {
	return fmt.Sprintf("rubberband=tempo=%s:pitch=%s", number(tempo), number(factor))
}

// pitchTail ends a pitch stage. The stage follows silence, so that rubberband gives out the last stretch of a short
// input; the result is cut and padded to exactly total samples.
func pitchTail(total int64) string {
	return fmt.Sprintf("atrim=end_sample=%d,apad=whole_len=%d,atrim=end_sample=%d,asetpts=PTS-STARTPTS", total, total, total)
}

// pitchSound plays the source samples [from, to) of a clip with a `pitch` effect and no tape speed: at its own speed
// for no retime, or at the constant speed ratio with the source's pitch for `keep`. Like retimeSound, it works on the
// clip's whole range and gives exactly total samples.
func pitchSound(rate int, ratio float64, f float64, from, to, total int64) string {
	return fmt.Sprintf("apad=whole_len=%d,atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS,apad=pad_len=%d,%s,%s",
		to, from, to, resamplePad, PitchFilter(ratio, f), pitchTail(total))
}

// shiftSound shifts the pitch of sound that already has the clip's samples, such as tape speed or a speed ramp.
func shiftSound(f float64, total int64) string {
	return fmt.Sprintf("apad=pad_len=%d,%s,%s", resamplePad, PitchFilter(1, f), pitchTail(total))
}

// PitchedSound is the sound of a clip with a constant speed (1 for none) and an optional pitch effect, for the source
// samples [from, to) and exactly total samples: tape speed and then a shift, or with keep the speed at the source's pitch.
// A speed ramp is built by the graph and shifted with shiftSound.
func PitchedSound(rate int, speed float64, pt *project.Pitch, from, to, total int64) string {
	switch {
	case pt != nil && pt.Keep:
		return pitchSound(rate, speed, pt.Factor(), from, to, total)
	case pt == nil && speed == 1:
		return ""
	case pt == nil:
		return retimeSound(rate, speed, from, to, total)
	case speed == 1:
		return pitchSound(rate, 1, pt.Factor(), from, to, total)
	}
	return retimeSound(rate, speed, from, to, total) + "," + shiftSound(pt.Factor(), total)
}
