package inspect

import "fmt"

// CheckName names one check of a verify report.
type CheckName string

// The checks of a verify report. Every check a report holds has one of these names, and Catalog describes each.
const (
	CheckVideoLength CheckName = "video_length"
	CheckAudioLength CheckName = "audio_length"
	CheckFrameCount  CheckName = "frame_count"
	CheckFormat      CheckName = "format"
	CheckBlack       CheckName = "black"
	CheckSilence     CheckName = "silence"
	CheckCuts        CheckName = "cuts"
	CheckKeyCoverage CheckName = "key_coverage"
	CheckHum         CheckName = "hum"
	CheckGradeEffect CheckName = "grade_effect"
	CheckTruePeak    CheckName = "true_peak"
	CheckLoudness    CheckName = "loudness"
)

// lengthFrames is how many frames a length or a cut position may be off before its check reports it.
const lengthFrames = 1.0

// CheckInfo describes one check for `dalcy guide`.
type CheckInfo struct {
	Name CheckName
	// Needs names the project setting that makes the check run, or is empty when every verify runs it.
	Needs string
	// Status is what a problem sets: StatusFail or StatusWarn.
	Status Status
	// Problem says when the check reports a problem. Its numbers come from the constants the check uses.
	Problem string
}

// Catalog lists the checks in the order a report holds them.
func Catalog() []CheckInfo {
	frames := fmt.Sprintf("%g frame", lengthFrames)
	return []CheckInfo{
		{CheckVideoLength, "", StatusFail, "the picture's length differs from the timeline's by more than " + frames},
		{CheckAudioLength, "", StatusFail, fmt.Sprintf("the sound's length differs from the timeline's mix by more than %s plus %g ms (one AAC frame)",
			frames, aacFrame*1000)},
		{CheckFrameCount, "", StatusFail, "the decoded frame count differs from the timeline's"},
		{CheckFormat, "", StatusFail, "the size, frame rate, codecs or sample rate differ from `output`"},
		{CheckBlack, "", StatusWarn, fmt.Sprintf("a black range of %g s or more lies where a media clip or first-track image should show", RangeSeconds)},
		{CheckSilence, "", StatusWarn, fmt.Sprintf("a silent range of %g s or more lies where a clip's source has sound at %g dB or louder", RangeSeconds, audibleDB)},
		{CheckCuts, "", StatusWarn, "no cut is detected within " + frames + " of a hard cut between two media files on the first track"},
		{CheckKeyCoverage, "a clip with chroma_key or luma_key", StatusWarn, fmt.Sprintf("a key clears less than %g%% or more than %g%% of the picture at the clip's first, middle or last frame", minCleared*100, maxCleared*100)},
		{CheckHum, "a clip with hum", StatusWarn, fmt.Sprintf("a stretch of %g s or more that plays alone shows the hum falling less than %g dB in the loudest notch band, or no hum in the source (under %g dB)", humSpan, humDrop, humAbsentDB)},
		{CheckGradeEffect, "an unmasked balance or vignette on a media clip", StatusWarn, fmt.Sprintf("the clip's middle frame does not show the effect: a vignette lowers the corners' share of the centre by under %g%%, or a zone of a balance moves the mean of a color it offsets the wrong way or by under %g of 255", minVignetteDrop*100, minBalanceShift)},
		{CheckTruePeak, "output.limiter", StatusFail, fmt.Sprintf("the true peak is above %g dBTP", TruePeakLimit)},
		{CheckLoudness, "output.loudness", StatusFail, fmt.Sprintf("the integrated loudness is more than %g LU from output.loudness; a render with no sound to measure only warns", LoudnessTolerance)},
	}
}

// catalogStatus returns what a problem of check name sets, so a report and the guide read one table.
func catalogStatus(name CheckName) Status {
	for _, c := range Catalog() {
		if c.Name == name {
			return c.Status
		}
	}
	return StatusFail
}
