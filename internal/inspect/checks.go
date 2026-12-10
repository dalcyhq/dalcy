package inspect

import (
	"fmt"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// CheckName names one check of a verify report.
type CheckName string

// The checks of a verify report. Every check a report holds has one of these names, and Catalog describes each.
const (
	CheckVideoLength  CheckName = "video_length"
	CheckAudioLength  CheckName = "audio_length"
	CheckFrameCount   CheckName = "frame_count"
	CheckFormat       CheckName = "format"
	CheckContainer    CheckName = "container"
	CheckCodecTag     CheckName = "codec_tag"
	CheckProfile      CheckName = "profile"
	CheckBlack        CheckName = "black"
	CheckSilence      CheckName = "silence"
	CheckCuts         CheckName = "cuts"
	CheckKeyCoverage  CheckName = "key_coverage"
	CheckHum          CheckName = "hum"
	CheckGradeEffect  CheckName = "grade_effect"
	CheckNoise        CheckName = "noise"
	CheckSharpness    CheckName = "sharpness"
	CheckBlend        CheckName = "blend"
	CheckWindowMotion CheckName = "window_motion"
	CheckMatte        CheckName = "matte"
	CheckCompress     CheckName = "compress"
	CheckTruePeak     CheckName = "true_peak"
	CheckLoudness     CheckName = "loudness"
	CheckCopyCut      CheckName = "copy_cut"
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

// Catalog lists the checks in the order the report of an ordinary render holds them. copy_cut is only in the report
// of a copy render, whose order copyProblem gives.
func Catalog() []CheckInfo {
	frames := fmt.Sprintf("%g frame", lengthFrames)
	return []CheckInfo{
		{CheckVideoLength, "", StatusFail, "the picture's length differs from the timeline's by more than " + frames},
		{CheckAudioLength, "", StatusFail, fmt.Sprintf("the sound's length, by its decoded samples or by its timestamps, differs from the timeline's mix by more than %s plus %g ms (one AAC frame), or the file gives no length by timestamps",
			frames, aacFrame*1000)},
		{CheckFrameCount, "", StatusFail, "the decoded frame count differs from the timeline's"},
		{CheckFormat, "", StatusFail, "the size, frame rate, codecs, sample rate or channel count differ from `output`"},
		{CheckContainer, "", StatusFail, "ffprobe's format name differs from the one the output file's extension names (" +
			strings.Join(project.ContainerExts(), ", ") + "); another extension is not compared"},
		{CheckCodecTag, tagNeeds(), StatusWarn, "the video's MP4 tag is not the one QuickTime and Safari need"},
		{CheckProfile, "output.video.codec " + strings.Join(project.EditCodecNames(), " or "), StatusFail,
			"ffprobe's pixel format, its profile name where it reports one, or in a .mov file its video tag differs from the ones the project's profile writes; a file whose probe has no pixel format reports 'not measured'"},
		{CheckBlack, "", StatusWarn, fmt.Sprintf("a black range of %g s or more lies where a media clip or first-track image should show", RangeSeconds)},
		{CheckSilence, "", StatusWarn, fmt.Sprintf("a silent range of %g s or more lies where a clip's source has sound at %g dB or louder", RangeSeconds, audibleDB)},
		{CheckCuts, "", StatusWarn, "no cut is detected within " + frames + " of a hard cut between two media files on the first track"},
		{CheckHum, "a clip with hum", StatusWarn, fmt.Sprintf("a stretch of %g s or more that plays alone shows the hum falling less than %g dB in the loudest notch band, or no hum in the source (under %g dB)", humSpan, humDrop, humAbsentDB)},
		{CheckKeyCoverage, "a clip with chroma_key or luma_key", StatusWarn, fmt.Sprintf("a key clears less than %g%% or more than %g%% of the picture at the clip's first, middle or last frame", minCleared*100, maxCleared*100)},
		{CheckGradeEffect, "an unmasked balance or vignette on a media clip", StatusWarn, fmt.Sprintf("the clip's middle frame does not show the effect: a vignette lowers the corners' share of the centre by under %g%%, or a zone of a balance moves the mean of a color it offsets the wrong way or by under %g of 255", minVignetteDrop*100, minBalanceShift)},
		{CheckWindowMotion, "a clip whose mask or shape_mask window has keys", StatusWarn, fmt.Sprintf("the matte of a keyed window is more than %g px (plus half its feather) from the position or size its keys give at the clip's first, middle or last frame, or the keys all have one value; size is judged only where the window is at least %g px on both sides and not for a feathered ellipse, and a thinner one reports 'size not measured: window too thin'", edgeTolerance, MinMeasuredSize)},
		{CheckMatte, "a clip whose mask or shape_mask has a matte", StatusWarn, "the matte, read at its file's own size through the graph the render uses, is black in every frame of the clip that the program shows, so a shape_mask clears the whole picture and a grade's mask changes none of it; a matte with light in any shown frame passes, and where the light falls is not judged"},
		{CheckNoise, "a clip with video_denoise", StatusWarn, fmt.Sprintf("a denoised clip keeps more than %g%% of its grain or less than %g%% of its edges at its middle frame, or has less than %g levels of grain to remove", maxNoise*100, minEdge*100, minGrain)},
		{CheckSharpness, "a clip of a video file with blur or sharpen", StatusWarn, fmt.Sprintf("a blur does not lower, or a sharpen does not raise, the mean step between neighbouring pixels of the shown clip frame where the effect is strongest, measured through the render's graph with its mask, or that frame has less than %g levels of detail; an unmasked effect must move it by %g%% or more, a masked one only the right way; an effect with no shown frame, or a fitted picture under %dx%d px, reports 'not measured'", flatDetail, minChange*100, minFocusSide, minFocusSide)},
		{CheckBlend, "a track with blend", StatusWarn, fmt.Sprintf("a clip's middle shown frame differs from the same frame stacked normally by under %g of 255; a clip under %g%% opaque there, a frame it does not show, a clip with a shape_mask, or a picture under %dx%d px reports 'not measured'", minBlendChange, minBlendOpacity*100, minBlendSide, minBlendSide)},
		{CheckCompress, "a clip with compress", StatusWarn, fmt.Sprintf("a clip with compress that plays for %g s or more has a level spread in the render, over the source's blocks louder than %g dB, that is not %g dB narrower than the source's; a track's compress is not checked, and "+compressSkips, compressSpan, quietDB, narrowing)},
		{CheckTruePeak, "output.limiter", StatusFail, fmt.Sprintf("the true peak is above %g dBTP", TruePeakLimit)},
		{CheckCopyCut, "output.copy", StatusFail, copyProblem()},
		{CheckLoudness, "output.loudness", StatusFail, fmt.Sprintf("the integrated loudness is more than %g LU from output.loudness; a render with no sound to measure only warns", LoudnessTolerance)},
	}
}

// tagNeeds names the video codecs whose MP4 files need a particular tag, from the codec table.
func tagNeeds() string {
	var names []string
	for _, c := range project.VideoCodecs {
		if c.MP4Tag != "" {
			names = append(names, fmt.Sprintf("%s (%s)", c.Name, c.MP4Tag))
		}
	}
	return "output.video.codec " + strings.Join(names, " or ") + " in a .mp4 file"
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
