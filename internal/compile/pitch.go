package compile

import "fmt"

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
