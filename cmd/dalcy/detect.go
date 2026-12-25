package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

const maxDetectSamples = 300

var framePTS = regexp.MustCompile(`pts_time:([0-9.+-]+)`)
var framePTSTicks = regexp.MustCompile(` pts:\s*(\S+)\s+pts_time:`)
var errNoDetectionFrame = errors.New("ffmpeg did not report the selected frame timestamp")

const detectFrameFilter = "scale=1280:720:force_original_aspect_ratio=decrease,showinfo"
const matteSeekTimeout = 10 * time.Second

type detectionClass struct {
	Name string `json:"name"`
	ID   int    `json:"id"`
}

type detection struct {
	Class      string     `json:"class"`
	ClassID    int        `json:"class_id"`
	Confidence float64    `json:"confidence"`
	Box        [4]float64 `json:"box"`
	TrackID    int        `json:"track_id,omitempty"`
}

type detectSample struct {
	At      float64     `json:"at"`
	Objects []detection `json:"objects"`
}

type emptyRange struct {
	From   float64 `json:"from"`
	To     float64 `json:"to"`
	Reason string  `json:"reason"`
}

type detectionTrack struct {
	ID             int     `json:"id"`
	Class          string  `json:"class"`
	ClassID        int     `json:"class_id"`
	From           float64 `json:"from"`
	To             float64 `json:"to"`
	Observations   int     `json:"observations"`
	MeanConfidence float64 `json:"mean_confidence"`
	MaxGap         float64 `json:"max_gap_s"`
}

const (
	maxDetectionsPerSample = 100
	maxTrackGapSeconds     = 2.0
)

func detectionTrackGap(every float64) float64 {
	// Allow one missed sample at close sampling intervals, with an overall gap cap.
	// The small margin covers frame timestamp rounding; longer gaps start a new track.
	return min(every*2+0.05, maxTrackGapSeconds)
}

func canBridgeOneMissedSample(every float64) bool {
	return 2*every <= maxTrackGapSeconds
}

func (a *app) detect(ctx context.Context, file string) int {
	classes, err := parseDetectionClasses(a.detectClasses)
	if err != nil {
		return a.fail(exitProject, "usage", err)
	}
	if !validDetectOptions(a.detectFrom, a.detectTo, a.detectEvery, a.detectMin, a.detectConfidence, a.detectFormat) || a.model == "" {
		return a.fail(exitProject, "usage", fmt.Errorf("detect needs a model, a valid time range, positive --every, nonnegative --min, and confidence from 0 to 1"))
	}
	if !validMatteEvery(a.detectMatteEvery, a.detectEvery, a.detectMatteOutput != "") {
		return a.fail(exitProject, "usage", fmt.Errorf("--matte-every requires --matte-out and must be positive and shorter than --every"))
	}
	if !validMatteTrackRules(a.detectMatteTrackPeak, a.detectMatteTrackSupport, a.detectMatteEvery > 0) {
		return a.fail(exitProject, "usage", fmt.Errorf("--matte-track-peak and --matte-track-support require --matte-every and must be from 0 to 1, with the support no higher than the peak"))
	}
	if !validMatteTrackConfidenceGate(a.detectConfidence, a.detectMatteTrackConfidenceGate, a.detectMatteOutput != "") {
		return a.fail(exitProject, "usage", fmt.Errorf("--matte-track-confidence-gate requires --matte-out and must exceed --confidence, up to 1"))
	}
	count, err := sampleCount(a.detectFrom, a.detectTo, a.detectEvery)
	if err != nil {
		return a.fail(exitProject, "usage", err)
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return a.fail(exitProject, "media", err)
	}
	tools, err := ffmpeg.Find(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return a.fail(exitFFmpeg, "cancelled", ctx.Err())
		}
		return a.fail(exitFFmpeg, "ffmpeg", err)
	}
	info, err := ffmpeg.NewProber(tools, "").Probe(ctx, abs)
	if err != nil {
		if ctx.Err() != nil {
			return a.fail(exitFFmpeg, "cancelled", ctx.Err())
		}
		return a.fail(exitProject, "media", err)
	}
	if info.Video == nil || a.detectFrom >= info.Video.Duration || a.detectTo > info.Video.Duration {
		return a.fail(exitProject, "usage", fmt.Errorf("detect range must fit the video duration"))
	}
	model, err := filepath.Abs(a.model)
	if err != nil {
		return a.fail(exitProject, "model", err)
	}
	if _, err := os.Stat(model); err != nil {
		return a.fail(exitProject, "model", err)
	}
	work, err := detectWorkDir()
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	defer removeDetectWorkDir(work)

	samples := make([]detectSample, 0, count)
	images := make([]string, 0, count)
	lastSeek := a.detectFrom
	seekMatteEnd := a.detectMatteOutput != "" && knownDetectionClock(info.Video)
	end, frame := a.detectTo, 0.0
	if a.detectMatteOutput != "" && info.Video.RateNum > 0 && info.Video.RateDen > 0 {
		end = matteSampleEnd(a.detectFrom, a.detectTo)
		frame = float64(info.Video.RateDen) / float64(info.Video.RateNum)
	}
	matteStep := matteSampleStep(a.detectFrom, a.detectTo, a.detectMatteEvery)
	if matteStep > 0 {
		// One decoding pass supplies every frame the detector reads, so no sample is sought on its own.
		fine, fineImages, err := extractMatteFrames(ctx, tools, info.Video, abs, work, a.detectFrom, a.detectTo, matteStep, seekMatteEnd)
		if err != nil {
			if ctx.Err() != nil {
				return a.fail(exitFFmpeg, "cancelled", ctx.Err())
			}
			return a.ffmpegFailed(err)
		}
		samples, images, count = fine, fineImages, 0
	}
	for i := 0; i < count; i++ {
		if err := ctx.Err(); err != nil {
			return a.fail(exitFFmpeg, "cancelled", err)
		}
		at, limit := min(a.detectFrom+float64(i)*a.detectEvery, a.detectTo), end
		if i == count-1 {
			limit = a.detectTo // The last sample is the frame at --to when no frame lies shortly before it.
			if !seekMatteEnd {
				// A seek gives the first frame at or after its time.
				at = max(a.detectFrom, end-frame)
			}
		}
		img := filepath.Join(work, fmt.Sprintf("frame-%03d.jpg", i))
		log := filepath.Join(work, fmt.Sprintf("ffmpeg-%03d.log", i))
		var pts float64
		if i == count-1 && seekMatteEnd {
			last, found, err := extractMatteLastSample(ctx, tools, info.Video, abs, work, img, log, lastSeek, end, a.detectTo)
			if err != nil {
				if ctx.Err() != nil {
					return a.fail(exitFFmpeg, "cancelled", ctx.Err())
				}
				return a.ffmpegFailed(err)
			}
			if !found {
				continue
			}
			pts = last
		} else {
			args := append(detectFrameInput(abs, at), "-frames:v", "1", "-vf", detectFrameFilter, "-update", "1", img)
			runErr := tools.Run(ctx, work, args, log, nil)
			var frameTime float64
			var frameErr error
			if runErr == nil {
				frameTime, frameErr = readFramePTS(log)
			}
			if seekMatteEnd && (emptyJPEGAtEOF(runErr) || errors.Is(frameErr, errNoDetectionFrame)) {
				empty, err := confirmEmptyMatteSeek(ctx, tools, info.Video, abs, work, img, log, at)
				if err != nil {
					if ctx.Err() != nil {
						return a.fail(exitFFmpeg, "cancelled", ctx.Err())
					}
					return a.fail(exitFFmpeg, "frame", err)
				}
				if empty {
					i = count - 2 // Later ordinary seeks at or beyond this EOF cannot return a frame.
					continue
				}
			}
			if runErr != nil {
				if ctx.Err() != nil {
					return a.fail(exitFFmpeg, "cancelled", ctx.Err())
				}
				return a.ffmpegFailed(runErr)
			}
			if frameErr != nil {
				return a.fail(exitFFmpeg, "frame", frameErr)
			}
			pts = frameTime - info.Video.StartTime
		}
		if pts < a.detectFrom || pts > limit || (len(samples) > 0 && pts <= samples[len(samples)-1].At) {
			continue
		}
		images = append(images, img)
		samples = append(samples, detectSample{At: pts, Objects: []detection{}})
		lastSeek = at
	}
	python := os.Getenv("DALCY_OPENVINO_PYTHON")
	if python == "" {
		python = "python3"
	}
	classArg, err := json.Marshal(classes)
	if err != nil {
		return a.fail(exitProject, "detector", err)
	}
	args := []string{"-c", openVINOCode, model, a.detectFormat, strconv.FormatFloat(a.detectConfidence, 'f', -1, 64), string(classArg)}
	args = append(args, images...)
	cmd := exec.CommandContext(ctx, python, args...)
	cmd.Stderr = a.stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return a.fail(exitFFmpeg, "cancelled", ctx.Err())
		}
		return a.fail(exitFFmpeg, "detector", fmt.Errorf("OpenVINO detection failed: %w", err))
	}
	var objects [][]detection
	if err := json.Unmarshal(out, &objects); err != nil {
		return a.fail(exitFFmpeg, "detector", err)
	}
	if len(objects) != len(samples) {
		return a.fail(exitFFmpeg, "detector", fmt.Errorf("detector returned %d frames for %d samples", len(objects), len(samples)))
	}
	for i := range samples {
		if len(objects[i]) > maxDetectionsPerSample {
			return a.fail(exitFFmpeg, "detector", fmt.Errorf("detector returned more than %d objects in one frame", maxDetectionsPerSample))
		}
		for _, object := range objects[i] {
			if object.Class == "" || object.ClassID < 0 || math.IsNaN(object.Confidence) || math.IsInf(object.Confidence, 0) ||
				object.Confidence < 0 || object.Confidence > 1 || !validNormalizedBox(object.Box) {
				return a.fail(exitFFmpeg, "detector", fmt.Errorf("detector returned an invalid class, confidence, or box"))
			}
		}
		samples[i].Objects = objects[i]
	}
	trackEvery, trackGap := a.detectEvery, detectionTrackGap(a.detectEvery)
	if matteStep > 0 {
		trackEvery, trackGap = matteStep, matteTrackGap(matteStep)
	}
	tracks := assignDetectionTracksWithin(samples, trackGap, matteStep > 0)
	allSamples := samples
	if matteStep > 0 {
		samples = reportedDetectionSamples(allSamples, a.detectFrom, a.detectEvery)
		// The report names only the tracks its samples show; the others were seen between them.
		listed := make(map[int]struct{})
		for _, sample := range samples {
			for _, object := range sample.Objects {
				listed[object.TrackID] = struct{}{}
			}
		}
		tracks = slices.DeleteFunc(tracks, func(track detectionTrack) bool {
			_, ok := listed[track.ID]
			return !ok
		})
	}
	var matteFile string
	var matteReport *matteCoverage
	if a.detectMatteOutput != "" {
		matteSamples := gateDetectionSamplesForMatte(allSamples, trackEvery, a.detectMatteTrackConfidenceGate)
		if a.detectMatteTrackPeak > 0 || a.detectMatteTrackSupport > 0 {
			matteSamples = confidentTrackSamples(matteSamples, a.detectMatteTrackPeak, a.detectMatteTrackSupport, matteSupportSeconds, trackGap)
			if countSampledDetections(matteSamples) == 0 && countSampledDetections(allSamples) > 0 {
				return a.fail(exitFFmpeg, "matte", fmt.Errorf("no matte was written: --matte-track-peak and --matte-track-support left out every detected box; leave out both options to draw them"))
			}
		}
		matteGap := trackGap
		var cuts []float64
		hold := 0.0 // without the cuts nothing may be held, as a box could reach the next shot
		if matteStep > 0 {
			cuts, err = readMatteCuts(filepath.Join(work, matteFramesLog), info.Video.StartTime)
			if err != nil {
				return a.fail(exitFFmpeg, "matte", err)
			}
			matteSamples, err = joinDetectionTracks(ctx, matteSamples, allSamples, cuts, trackGap, matteJoinSeconds)
			if err != nil {
				return a.fail(exitFFmpeg, "cancelled", err)
			}
			matteGap, hold = max(trackGap, matteJoinSeconds), trackGap
		}
		coverage, err := writeDetectionMatteWithin(ctx, tools, info.Video, matteSamples, a.detectFrom, a.detectTo, trackEvery,
			matteGap, cuts, hold, a.detectMatteOutput, a.detectMattePadding, work)
		if err != nil {
			return a.fail(exitFFmpeg, "matte", err)
		}
		matteReport = coverage
		if matteStep > 0 {
			matteReport.Sampling = &matteSampling{EverySeconds: matteStep, Frames: len(allSamples),
				BridgeSeconds: trackGap, JoinSeconds: matteJoinSeconds, TrackPeakConfidence: a.detectMatteTrackPeak,
				SupportConfidence: a.detectMatteTrackSupport, Rule: matteSamplingRule(a.detectMatteTrackPeak, a.detectMatteTrackSupport)}
		}
		if a.detectMatteTrackConfidenceGate > 0 {
			gate := a.detectMatteTrackConfidenceGate
			before, after := countSampledDetections(allSamples), countSampledDetections(matteSamples)
			matteReport.TrackConfidenceGate = &gate
			matteReport.SampledDetectionsBeforeGate = &before
			matteReport.SampledDetectionsUsed = &after
			matteReport.TrackConfidenceGateRule = matteTrackConfidenceGateRule
		}
		matteFile = filepath.ToSlash(a.detectMatteOutput)
	}
	classesPresent := make([]string, len(classes))
	for i, class := range classes {
		classesPresent[i] = class.Name
	}
	result := map[string]any{
		"file":  file,
		"range": map[string]float64{"from": a.detectFrom, "to": a.detectTo},
		"model": filepath.Base(model), "format": a.detectFormat, "classes": classesPresent,
		"sample_every_s": a.detectEvery, "minimum_confidence": a.detectConfidence, "samples": samples, "tracks": tracks,
		"tracking": map[string]any{
			"method":                                   "greedy class match ordered by box overlap then center distance; with --matte-every the track seen last is matched first and a box more than twice or less than half its size is not taken",
			"identities_guaranteed":                    false,
			"gaps_over_2_seconds_start_a_new_track":    true,
			"one_missed_sample_interpolation_possible": canBridgeOneMissedSample(a.detectEvery),
			"maximum_gap_cap_seconds":                  maxTrackGapSeconds,
		},
		"coverage": map[string]any{
			"complete": false, "sampled_frames": len(samples),
			"between_sample_frames_checked": false,
			"warning":                       "Only the listed timestamps were checked. Boxes may be interpolated across one missed sample when the observed PTS gap fits the configured cap; timestamp rounding can leave it uncovered. matte_coverage lists interpolated ranges as uncertain. Longer gaps stay uncovered. The detector can miss faces or objects between samples.",
		},
		"suggested_empty_ranges": emptyRanges(samples, a.detectMin),
		"warning":                "Review every sampled detection and any generated matte. Sampling can miss objects between frames, and the selected model can miss objects. A matte is a proposal, not proof that every face is covered.",
	}
	if matteFile != "" {
		result["matte_file"] = matteFile
		result["matte_source"] = strconv.FormatFloat(a.detectFrom, 'f', -1, 64) + "s" // `source` of a clip's own matte
		result["matte_padding_fraction"] = a.detectMattePadding
		result["matte_coverage"] = matteReport
	}
	return a.emit(result)
}

const (
	// maxMatteSampleFrames is the most frames the detector reads for one matte; a longer range is read less often.
	maxMatteSampleFrames = 3000
	// matteSupportSeconds is how near in time a supporting box must be for --matte-track-support to draw a box.
	matteSupportSeconds = 0.5
	// matteSupportedBoxes is how many supporting boxes let a track pass --matte-track-peak without reaching the peak:
	// a face found steadily at a middling score is drawn.
	matteSupportedBoxes = 3
	// matteBridgedSamples is how many missed frames in a row a track is carried across.
	matteBridgedSamples = 5
	// matteJoinSeconds is the longest time between the last box of one track and the first box of another that the
	// matte draws across when both look like the same subject.
	matteJoinSeconds = 1.05
	matteCutScore    = 10 // scdet score of a cut, ffmpeg's default
)

var matteCutTime = regexp.MustCompile(`lavfi\.scd\.time: (\S+)`)

// matteSamplingRule says which boxes the matte draws. A rule of 0 is off.
func matteSamplingRule(peak, support float64) string {
	rule := "The matte is drawn from frames read at every_s, not only from the listed samples, and a track is carried across at most bridge_s without a detection. When a track ends and another starts near the same place within join_s, the box moves from one to the other, except across a cut or when both were seen apart."
	if peak == 0 && support == 0 {
		return rule + " Every detected box is drawn."
	}
	rule += " A short or weak detection can stay uncovered:"
	if peak > 0 {
		rule += fmt.Sprintf(" a track is drawn only when one of its boxes reaches %g", peak)
		if support > 0 {
			rule += fmt.Sprintf(" or %d of them reach %g", matteSupportedBoxes, support)
		}
		rule += "."
	}
	if support > 0 {
		rule += fmt.Sprintf(" A box is drawn only within %g seconds of a box of its track that reaches %g. A weaker stretch between two such parts of a track is covered too: always up to bridge_s, and up to join_s on the same conditions as between two tracks.", matteSupportSeconds, support)
	}
	return rule
}

type matteSampling struct {
	EverySeconds        float64 `json:"every_s"`
	Frames              int     `json:"frames"`
	BridgeSeconds       float64 `json:"bridge_s"`
	JoinSeconds         float64 `json:"join_s"`
	TrackPeakConfidence float64 `json:"track_peak_confidence,omitempty"`
	SupportConfidence   float64 `json:"support_confidence,omitempty"`
	Rule                string  `json:"rule"`
}

func validMatteEvery(matteEvery, every float64, hasMatte bool) bool {
	if matteEvery == 0 {
		return true
	}
	return hasMatte && !math.IsNaN(matteEvery) && !math.IsInf(matteEvery, 0) && matteEvery > 0 && matteEvery < every
}

func validMatteTrackRules(peak, support float64, hasMatteEvery bool) bool {
	if peak == 0 && support == 0 {
		return true
	}
	return hasMatteEvery && peak >= 0 && peak <= 1 && support >= 0 && support <= 1 && (peak == 0 || support <= peak)
}

// matteSampleStep is the spacing of the frames read for a matte, or 0 when only the samples are read.
func matteSampleStep(from, to, matteEvery float64) float64 {
	if matteEvery <= 0 {
		return 0
	}
	// The selector's margins widen the range by a millisecond and shorten the step by at most 2%. Three
	// frames are kept free: the first of the range, its last frame, which is read on its own, and one for rounding.
	return max(matteEvery, (to-from+0.001)/(0.98*(maxMatteSampleFrames-3)))
}

// matteSampleEnd is the time before which the detector looks for a matte. A frame at to is the first one after the range,
// often of the next shot, and its box would pull the matte off the subject. The margin keeps that frame out when to or a
// timestamp was rounded. The matte itself still has every frame of the range: the last ones hold the last sample's boxes.
func matteSampleEnd(from, to float64) float64 {
	return to - min(0.0005, (to-from)/2)
}

// matteEndsAt reports whether a sample is so near to, the end of the range, that no nominal frame lies between them.
func matteEndsAt(at, to, frame float64) bool { return to-at <= 1.5*frame }

// matteStepMargin lets a frame whose timestamp was rounded still count as one step after the frame before it.
func matteStepMargin(step float64) float64 {
	return min(0.002, step*0.02)
}

func matteTrackGap(step float64) float64 {
	return min(step*matteBridgedSamples+step/2, maxTrackGapSeconds)
}

// matteFramesLog is the FFmpeg log of extractMatteFrames in the work folder.
const matteFramesLog = "ffmpeg-matte-frames.log"

// readMatteCuts returns the times of the cuts FFmpeg found while it read the matte frames, relative to the first frame
// of the source. A cut's time is that of the first frame after it.
func readMatteCuts(log string, start float64) ([]float64, error) {
	data, err := os.ReadFile(log)
	if err != nil {
		return nil, err
	}
	var cuts []float64
	for _, match := range matteCutTime.FindAllSubmatch(data, -1) {
		at, err := strconv.ParseFloat(string(match[1]), 64)
		if err != nil {
			return nil, fmt.Errorf("ffmpeg reported an invalid cut time: %w", err)
		}
		cuts = append(cuts, at-start)
	}
	return cuts, nil
}

// extractMatteFrames decodes the range once and keeps one frame per step, plus the last frame of the range when the
// source clock is known. Every returned sample has an image; the times are relative to the first frame of the source.
func extractMatteFrames(ctx context.Context, tools *ffmpeg.Tools, video *ffmpeg.VideoStream, file, work string,
	from, to, step float64, seekEnd bool) ([]detectSample, []string, error) {
	// The JPEGs are written at high quality: at FFmpeg's default the compression blurs a small face enough to lose it.
	// The half-millisecond margins keep a frame whose timestamp was rounded when it was written as decimal seconds.
	first, last := from+video.StartTime-0.0005, to+video.StartTime+0.0005
	end, frame, tail := matteSampleEnd(from, to), 0.0, ""
	if video.RateNum > 0 && video.RateDen > 0 {
		frame = float64(video.RateDen) / float64(video.RateNum)
	}
	if !seekEnd {
		// No seek adds the last frame before end, so this pass keeps it whatever the step.
		tail = fmt.Sprintf("+gte(t\\,%.6f)", end+video.StartTime-frame)
	}
	filter := fmt.Sprintf("scdet=threshold=%d,select='gte(t\\,%.6f)*lte(t\\,%.6f)*(isnan(prev_selected_t)+gte(t-prev_selected_t\\,%.9f)%s)',%s",
		matteCutScore, first, last, step-matteStepMargin(step), tail, detectFrameFilter)
	args := []string{"-hide_banner", "-loglevel", "info", "-nostdin", "-y", "-ss", strconv.FormatFloat(from, 'f', 6, 64),
		"-t", strconv.FormatFloat(to-from+1, 'f', 6, 64), "-copyts", "-i", file, "-map", "0:v:0",
		"-vf", filter, "-fps_mode", "passthrough", "-frames:v", strconv.Itoa(maxMatteSampleFrames - 1),
		"-q:v", "2", "-start_number", "0", filepath.Join(work, "matte-%05d.jpg")}
	log := filepath.Join(work, matteFramesLog)
	// A range past the last frame selects nothing, and FFmpeg then fails to open the JPEG encoder.
	if err := tools.Run(ctx, work, args, log, nil); err != nil && !emptyJPEGAtEOF(err) {
		return nil, nil, err
	}
	data, err := os.ReadFile(log)
	if err != nil {
		return nil, nil, err
	}
	var samples []detectSample
	var images []string
	for index, match := range framePTS.FindAllSubmatch(data, -1) {
		pts, err := strconv.ParseFloat(string(match[1]), 64)
		if err != nil || math.IsNaN(pts) || math.IsInf(pts, 0) {
			return nil, nil, fmt.Errorf("ffmpeg reported an invalid frame timestamp")
		}
		img := filepath.Join(work, fmt.Sprintf("matte-%05d.jpg", index))
		if _, err := os.Stat(img); err != nil {
			return nil, nil, fmt.Errorf("ffmpeg reported a frame it did not write: %w", err)
		}
		at := pts - video.StartTime
		if at < from || at > to || (len(samples) > 0 && at <= samples[len(samples)-1].At) {
			continue
		}
		samples = append(samples, detectSample{At: at, Objects: []detection{}})
		images = append(images, img)
	}
	inside := len(samples)
	for inside > 0 && samples[inside-1].At > end {
		inside--
	}
	if seekEnd || inside > 0 && matteEndsAt(samples[inside-1].At, to, frame) {
		samples, images = samples[:inside], images[:inside]
	}
	if !seekEnd {
		return samples, images, nil
	}
	earlier := from
	if len(samples) > 0 {
		earlier = samples[len(samples)-1].At
	}
	img := filepath.Join(work, "matte-end.jpg")
	at, found, err := extractMatteLastSample(ctx, tools, video, file, work, img, filepath.Join(work, "ffmpeg-matte-end.log"), earlier, end, to)
	if err != nil {
		return nil, nil, err
	}
	if found && at >= from && at <= to && (len(samples) == 0 || at > samples[len(samples)-1].At) {
		samples = append(samples, detectSample{At: at, Objects: []detection{}})
		images = append(images, img)
	}
	return samples, images, nil
}

// reportedDetectionSamples keeps the frames nearest the --every grid, and the last frame, out of the frames read
// for a matte, so the report stays the size the caller asked for.
func reportedDetectionSamples(all []detectSample, from, every float64) []detectSample {
	reported := make([]detectSample, 0, len(all))
	next := from
	for index, sample := range all {
		if sample.At < next-1e-6 && index != len(all)-1 {
			continue
		}
		reported = append(reported, sample)
		for next <= sample.At+1e-6 {
			next += every
		}
	}
	return reported
}

// confidentTrackSamples keeps the boxes the matte draws. A track is kept when its best box reaches peak, or when
// matteSupportedBoxes of its boxes reach a support above 0. Of that track only the boxes within the given seconds of one
// of its boxes at or above support are kept. A dropped stretch no longer than bridge is kept after all, as the matte
// would interpolate across it anyway. Each remaining run of kept boxes becomes a track of its own, so the matte does not
// interpolate across a longer dropped stretch unless joinDetectionTracks joins the two sides.
func confidentTrackSamples(samples []detectSample, peak, support, within, bridge float64) []detectSample {
	type observation struct {
		sample, object int
	}
	tracks := make(map[int][]observation)
	nextID := 1
	for sampleIndex, sample := range samples {
		for objectIndex, object := range sample.Objects {
			tracks[object.TrackID] = append(tracks[object.TrackID], observation{sample: sampleIndex, object: objectIndex})
			nextID = max(nextID, object.TrackID+1)
		}
	}
	filtered := make([]detectSample, len(samples))
	for index, sample := range samples {
		filtered[index] = detectSample{At: sample.At, Objects: make([]detection, 0, len(sample.Objects))}
	}
	ids := make([]int, 0, len(tracks))
	for id := range tracks {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		track := tracks[id]
		best := 0.0
		var strong []float64
		for _, seen := range track {
			confidence := samples[seen.sample].Objects[seen.object].Confidence
			best = max(best, confidence)
			if confidence >= support {
				strong = append(strong, samples[seen.sample].At)
			}
		}
		if best < peak && (support == 0 || len(strong) < matteSupportedBoxes) {
			continue
		}
		near := make([]bool, len(track))
		lastNear := -1
		for index, seen := range track {
			at := samples[seen.sample].At
			next, _ := slices.BinarySearch(strong, at)
			near[index] = (next < len(strong) && strong[next]-at <= within+1e-9) || (next > 0 && at-strong[next-1] <= within+1e-9)
			if !near[index] {
				continue
			}
			if lastNear >= 0 && at-samples[track[lastNear].sample].At <= bridge+1e-9 {
				for between := lastNear + 1; between < index; between++ {
					near[between] = true
				}
			}
			lastNear = index
		}
		runID, inRun := id, false
		for index, seen := range track {
			if !near[index] {
				if inRun {
					runID, inRun = nextID, false
					nextID++
				}
				continue
			}
			inRun = true
			object := samples[seen.sample].Objects[seen.object]
			object.TrackID = runID
			filtered[seen.sample].Objects = append(filtered[seen.sample].Objects, object)
		}
	}
	return filtered
}

// joinDetectionTracks gives the drawn boxes of two tracks one track when the second starts at most within seconds after
// the first ends, near the same place and at a like size, so the matte moves the box from the one to the other. Tracks
// are not joined across a cut, and one that goes across a cut becomes two. They are not joined either when all, the samples before any box was left out, shows the two apart: those are two
// subjects. A track with a gap longer than bridge counts as two. Two stretches of one track that the track rules drew apart
// are joined in the same way: a face that stays in place stays covered through a short weak stretch. Each track continues
// the nearest one that has ended.
func joinDetectionTracks(ctx context.Context, drawn, all []detectSample, cuts []float64, bridge, within float64) ([]detectSample, error) {
	const maxCenterDistance, maxSizeRatio = 1.0, 1.6
	type run struct {
		id, source  int // the track in the result and in all
		first, last [4]float64
		classID     int
		from, to    float64
		continued   bool
	}
	var runs []run
	current := make(map[int]int) // drawn track -> its latest run
	joined := make([]detectSample, len(drawn))
	for si, sample := range drawn {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		joined[si] = detectSample{At: sample.At, Objects: slices.Clone(sample.Objects)}
		for oi, object := range sample.Objects {
			index, ok := current[object.TrackID]
			if !ok || sample.At-runs[index].to > bridge+1e-9 || cutBetween(cuts, runs[index].to, sample.At) {
				source := slices.IndexFunc(all[si].Objects, func(o detection) bool { return o.ClassID == object.ClassID && o.Box == object.Box })
				index = len(runs)
				runs = append(runs, run{id: index + 1, source: all[si].Objects[source].TrackID, first: object.Box, classID: object.ClassID, from: sample.At})
				current[object.TrackID] = index
			}
			runs[index].last, runs[index].to = object.Box, sample.At
			joined[si].Objects[oi].TrackID = index
		}
	}
	var open []int // the runs a later one can still continue; runs start in time order
	for j, b := range runs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		open = slices.DeleteFunc(open, func(i int) bool { return runs[i].continued || b.from-runs[i].to > within+1e-9 })
		best, nearest := -1, maxCenterDistance
		for _, i := range open {
			a := runs[i]
			distance := boxCenterDistance(a.last, b.first)
			if a.classID != b.classID || b.from <= a.to || distance > nearest ||
				boxSizeRatio(a.last, b.first) > maxSizeRatio ||
				cutBetween(cuts, a.to, b.from) ||
				tracksSeenApart(all, a.source, b.source, a.to-within, b.from+within) {
				continue
			}
			best, nearest = i, distance
		}
		if best >= 0 {
			runs[best].continued, runs[j].id = true, runs[best].id
		}
		open = append(open, j)
	}
	for _, sample := range joined {
		for oi := range sample.Objects {
			sample.Objects[oi].TrackID = runs[sample.Objects[oi].TrackID].id
		}
	}
	return joined, nil
}

// cutBetween reports whether the picture cuts to another shot after the frame at from, up to the frame at to.
func cutBetween(cuts []float64, from, to float64) bool {
	return slices.ContainsFunc(cuts, func(cut float64) bool { return cut > from+1e-6 && cut <= to+1e-6 })
}

// tracksSeenApart tells whether one sample between from and to, both included, shows two tracks at places that hardly
// overlap.
func tracksSeenApart(samples []detectSample, a, b int, from, to float64) bool {
	const minIoU = 0.1
	first, _ := slices.BinarySearchFunc(samples, from, func(sample detectSample, at float64) int { return cmp.Compare(sample.At, at) })
	count, _ := slices.BinarySearchFunc(samples[first:], to, func(sample detectSample, at float64) int {
		if sample.At <= at {
			return -1
		}
		return 1
	})
	return a != b && slices.ContainsFunc(samples[first:first+count], func(sample detectSample) bool {
		ai := slices.IndexFunc(sample.Objects, func(o detection) bool { return o.TrackID == a })
		bi := slices.IndexFunc(sample.Objects, func(o detection) bool { return o.TrackID == b })
		return ai >= 0 && bi >= 0 &&
			boxIoU(sample.Objects[ai].Box, sample.Objects[bi].Box) < minIoU
	})
}

const matteTrackConfidenceGateRule = "A box is used when it meets the gate, or when its track met the gate on the immediately preceding sample. A gap over 1.5 sample intervals resets that evidence."

func validMatteTrackConfidenceGate(detectConfidence, gate float64, hasMatte bool) bool {
	if gate == 0 {
		return true
	}
	return hasMatte && !math.IsNaN(gate) && !math.IsInf(gate, 0) && gate > detectConfidence && gate <= 1
}

func gateDetectionSamplesForMatte(samples []detectSample, every, gate float64) []detectSample {
	if gate == 0 {
		return samples
	}
	filtered := make([]detectSample, len(samples))
	previousStrong := make(map[int]struct{})
	for sampleIndex, sample := range samples {
		if sampleIndex > 0 {
			gap := sample.At - samples[sampleIndex-1].At
			if gap <= 0 || gap > every*1.5 {
				clear(previousStrong)
			}
		}
		filtered[sampleIndex] = detectSample{At: sample.At, Objects: make([]detection, 0, len(sample.Objects))}
		currentStrong := make(map[int]struct{})
		for _, object := range sample.Objects {
			if object.Confidence >= gate {
				filtered[sampleIndex].Objects = append(filtered[sampleIndex].Objects, object)
				if object.TrackID > 0 {
					currentStrong[object.TrackID] = struct{}{}
				}
				continue
			}
			if _, ok := previousStrong[object.TrackID]; ok && object.TrackID > 0 {
				filtered[sampleIndex].Objects = append(filtered[sampleIndex].Objects, object)
			}
		}
		previousStrong = currentStrong
	}
	return filtered
}

func countSampledDetections(samples []detectSample) int {
	count := 0
	for _, sample := range samples {
		count += len(sample.Objects)
	}
	return count
}

type trackMatch struct {
	id      int
	class   string
	classID int
	lastAt  float64
	lastBox [4]float64
	count   int
	confSum float64
	from    float64
	maxGap  float64
}

type trackCandidate struct {
	track  int
	object int
	iou    float64
	dist   float64
	lastAt float64
}

func assignDetectionTracks(samples []detectSample, every float64) []detectionTrack {
	return assignDetectionTracksWithin(samples, detectionTrackGap(every), false)
}

// assignDetectionTracksWithin continues a track across at most maxGap seconds without a detection. Two rules
// hold only for closeFrames, a few frames apart. The track seen last takes a box first: a face that crosses the frame
// fast otherwise goes to an older track that ended where the face now is, and the mask stays behind. A track never
// takes a box more than twice or less than half the size of its last one: that is another subject.
func assignDetectionTracksWithin(samples []detectSample, maxGap float64, closeFrames bool) []detectionTrack {
	const minIoU = 0.02
	const maxCenterDistance = 1.5
	const maxCloseSizeRatio = 2
	active := make(map[int]*trackMatch)
	allTracks := make(map[int]*trackMatch)
	nextID := 1
	for si := range samples {
		sample := &samples[si]
		ids := make([]int, 0, len(active))
		for id, track := range active {
			if sample.At-track.lastAt <= maxGap {
				ids = append(ids, id)
			} else {
				delete(active, id)
			}
		}
		slices.Sort(ids)
		candidates := make([]trackCandidate, 0, len(ids)*len(sample.Objects))
		for _, id := range ids {
			track := active[id]
			for oi, object := range sample.Objects {
				if object.ClassID != track.classID || closeFrames && boxSizeRatio(track.lastBox, object.Box) > maxCloseSizeRatio {
					continue
				}
				iou := boxIoU(track.lastBox, object.Box)
				distance := boxCenterDistance(track.lastBox, object.Box)
				if iou >= minIoU || distance <= maxCenterDistance {
					candidates = append(candidates, trackCandidate{track: id, object: oi, iou: iou, dist: distance, lastAt: track.lastAt})
				}
			}
		}
		slices.SortFunc(candidates, func(a, b trackCandidate) int {
			if closeFrames && a.lastAt != b.lastAt {
				return cmp.Compare(b.lastAt, a.lastAt)
			}
			if a.iou != b.iou {
				return cmp.Compare(b.iou, a.iou)
			}
			if a.dist != b.dist {
				return cmp.Compare(a.dist, b.dist)
			}
			if a.track != b.track {
				return cmp.Compare(a.track, b.track)
			}
			return cmp.Compare(a.object, b.object)
		})
		matchedTracks, matchedObjects := map[int]struct{}{}, map[int]struct{}{}
		for _, candidate := range candidates {
			if _, ok := matchedTracks[candidate.track]; ok {
				continue
			}
			if _, ok := matchedObjects[candidate.object]; ok {
				continue
			}
			track := active[candidate.track]
			object := &sample.Objects[candidate.object]
			object.TrackID = candidate.track
			track.maxGap = max(track.maxGap, sample.At-track.lastAt)
			track.lastAt, track.lastBox = sample.At, object.Box
			track.count++
			track.confSum += object.Confidence
			matchedTracks[candidate.track] = struct{}{}
			matchedObjects[candidate.object] = struct{}{}
		}
		for oi := range sample.Objects {
			if _, ok := matchedObjects[oi]; ok {
				continue
			}
			object := &sample.Objects[oi]
			id := nextID
			nextID++
			object.TrackID = id
			track := &trackMatch{id: id, class: object.Class, classID: object.ClassID, lastAt: sample.At,
				lastBox: object.Box, count: 1, confSum: object.Confidence, from: sample.At}
			active[id], allTracks[id] = track, track
		}
	}
	tracks := make([]detectionTrack, 0, len(allTracks))
	for _, track := range allTracks {
		tracks = append(tracks, detectionTrack{ID: track.id, Class: track.class, ClassID: track.classID,
			From: track.from, To: track.lastAt, Observations: track.count,
			MeanConfidence: track.confSum / float64(track.count), MaxGap: track.maxGap})
	}
	slices.SortFunc(tracks, func(a, b detectionTrack) int { return cmp.Compare(a.ID, b.ID) })
	return tracks
}

func boxIoU(a, b [4]float64) float64 {
	x1, y1 := max(a[0], b[0]), max(a[1], b[1])
	x2, y2 := min(a[2], b[2]), min(a[3], b[3])
	intersection := max(x2-x1, 0) * max(y2-y1, 0)
	areaA := max(a[2]-a[0], 0) * max(a[3]-a[1], 0)
	areaB := max(b[2]-b[0], 0) * max(b[3]-b[1], 0)
	return intersection / max(areaA+areaB-intersection, math.SmallestNonzeroFloat64)
}

func boxCenterDistance(a, b [4]float64) float64 {
	ax, ay := (a[0]+a[2])/2, (a[1]+a[3])/2
	bx, by := (b[0]+b[2])/2, (b[1]+b[3])/2
	return math.Hypot(ax-bx, ay-by) / max(math.Hypot(a[2]-a[0], a[3]-a[1]), math.Hypot(b[2]-b[0], b[3]-b[1]))
}

// boxSizeRatio is the longer diagonal over the shorter one.
func boxSizeRatio(a, b [4]float64) float64 {
	sizeA, sizeB := math.Hypot(a[2]-a[0], a[3]-a[1]), math.Hypot(b[2]-b[0], b[3]-b[1])
	return max(sizeA, sizeB) / min(sizeA, sizeB)
}

func validDetectOptions(from, to, every, minDuration, confidence float64, format string) bool {
	return !math.IsNaN(from) && !math.IsInf(from, 0) && from >= 0 &&
		!math.IsNaN(to) && !math.IsInf(to, 0) && to > from &&
		!math.IsNaN(every) && !math.IsInf(every, 0) && every > 0 &&
		!math.IsNaN(minDuration) && !math.IsInf(minDuration, 0) && minDuration >= 0 &&
		!math.IsNaN(confidence) && !math.IsInf(confidence, 0) && confidence >= 0 && confidence <= 1 &&
		(format == "coco6" || format == "ssd7")
}

func sampleCount(from, to, every float64) (int, error) {
	n := math.Ceil((to - from) / every)
	if n > maxDetectSamples-1 {
		return 0, fmt.Errorf("detect range would need more than %d samples; increase --every", maxDetectSamples)
	}
	return int(n) + 1, nil
}

func parseDetectionClasses(value string) ([]detectionClass, error) {
	var classes []detectionClass
	seenNames := make(map[string]struct{})
	seenIDs := make(map[int]struct{})
	for _, item := range strings.Split(value, ",") {
		name, idText, ok := strings.Cut(strings.TrimSpace(item), ":")
		if !ok || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("invalid class %q; use name:id, for example person:0", item)
		}
		id, err := strconv.Atoi(idText)
		if err != nil || id < 0 {
			return nil, fmt.Errorf("invalid class id in %q; ids must be nonnegative integers", item)
		}
		name = strings.TrimSpace(name)
		if _, ok := seenNames[name]; ok {
			return nil, fmt.Errorf("class name %q is repeated", name)
		}
		if _, ok := seenIDs[id]; ok {
			return nil, fmt.Errorf("class id %d is repeated", id)
		}
		seenNames[name] = struct{}{}
		seenIDs[id] = struct{}{}
		classes = append(classes, detectionClass{Name: name, ID: id})
	}
	if len(classes) == 0 {
		return nil, errors.New("at least one detection class is required")
	}
	return classes, nil
}

func emptyRanges(samples []detectSample, minDuration float64) []emptyRange {
	ranges := make([]emptyRange, 0)
	for start := 0; start < len(samples); {
		if len(samples[start].Objects) != 0 {
			start++
			continue
		}
		end := start
		for end+1 < len(samples) && len(samples[end+1].Objects) == 0 {
			end++
		}
		if end > start && samples[end].At-samples[start].At >= minDuration {
			ranges = append(ranges, emptyRange{
				From: samples[start].At, To: samples[end].At,
				Reason: "no selected class detected at these sampled timestamps; intervening frames were not checked",
			})
		}
		start = end + 1
	}
	return ranges
}

func detectWorkDir() (string, error) {
	root, err := filepath.Abs(".tmp")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(root, "dalcy-detect-")
}

func removeDetectWorkDir(path string) {
	root, rootErr := filepath.Abs(".tmp")
	abs, absErr := filepath.Abs(path)
	if rootErr != nil || absErr != nil || filepath.Dir(abs) != root || filepath.Base(abs) == "." || filepath.Base(abs) == ".." {
		return
	}
	_ = os.RemoveAll(abs)
}

func readFramePTS(path string) (float64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	matches := framePTS.FindAllSubmatch(data, -1)
	if len(matches) == 0 {
		return 0, errNoDetectionFrame
	}
	pts, err := strconv.ParseFloat(string(matches[0][1]), 64)
	if err != nil || math.IsNaN(pts) || math.IsInf(pts, 0) {
		return 0, fmt.Errorf("ffmpeg reported an invalid frame timestamp")
	}
	return pts, nil
}

func detectFrameInput(file string, at float64) []string {
	return []string{"-hide_banner", "-loglevel", "info", "-nostdin", "-y", "-ss",
		strconv.FormatFloat(at, 'f', 6, 64), "-copyts", "-i", file, "-map", "0:v:0"}
}

// An empty seek can make FFmpeg 9.1 try to open MJPEG before a frame sets the color range.
func emptyJPEGAtEOF(err error) bool {
	var failed *ffmpeg.RunError
	if !errors.As(err, &failed) {
		return false
	}
	tail := strings.Join(failed.Tail, "\n")
	return strings.Contains(tail, "No filtered frames for output stream") &&
		strings.Contains(tail, "Could not open encoder before EOF") &&
		strings.Contains(tail, "Non full-range YUV is non-standard")
}

func confirmEmptyMatteSeek(ctx context.Context, tools *ffmpeg.Tools, video *ffmpeg.VideoStream,
	file, work, img, log string, at float64) (bool, error) {
	if _, err := os.Stat(img); !os.IsNotExist(err) {
		return false, nil
	}
	if _, found, err := readFramePTSTicks(log, video, false, nil); err != nil || found {
		return false, err
	}
	scanCtx, cancel := context.WithTimeout(ctx, matteSeekTimeout)
	defer cancel()
	args := append([]string{"-xerror"}, detectFrameInput(file, at)...)
	args = append(args, "-frames:v", "1", "-vf", "showinfo", "-f", "null", "-")
	if err := tools.Run(scanCtx, work, args, log, nil); err != nil {
		return false, fmt.Errorf("confirm empty matte seek: %w", err)
	}
	_, found, err := readFramePTSTicks(log, video, false, nil)
	return !found, err
}

// extractMatteLastSample gives the last frame up to end. When that one is far from to, as in a source of variable frame
// rate, the matte would lose the time between them, so the last frame up to to is taken instead.
func extractMatteLastSample(ctx context.Context, tools *ffmpeg.Tools, video *ffmpeg.VideoStream,
	file, work, img, log string, earlier, end, to float64) (float64, bool, error) {
	at, found, err := extractMatteEndpoint(ctx, tools, video, file, work, img, log, earlier, end)
	if err != nil || end >= to || found && matteEndsAt(at, to, float64(video.RateDen)/float64(max(video.RateNum, 1))) {
		return at, found, err
	}
	return extractMatteEndpoint(ctx, tools, video, file, work, img, log, earlier, to)
}

// extractMatteEndpoint finds an actual endpoint frame before asking FFmpeg to encode a JPEG.
func extractMatteEndpoint(ctx context.Context, tools *ffmpeg.Tools, video *ffmpeg.VideoStream,
	file, work, img, log string, earlier, to float64) (float64, bool, error) {
	end := math.Nextafter(to*float64(video.TickDen)/float64(video.TickNum), math.Inf(1))
	if end >= math.MaxInt64 || float64(video.FirstPTS)+end >= math.MaxInt64 {
		return 0, false, fmt.Errorf("matte endpoint is outside the timestamp range")
	}
	endPTS := video.FirstPTS + int64(end) + 1
	timeBase := fmt.Sprintf("settb=%d/%d,", video.TickNum, video.TickDen)
	filter := fmt.Sprintf("%strim=end_pts=%d,showinfo", timeBase, endPTS)
	relative := func(pts int64) float64 {
		return float64(pts-video.FirstPTS) * float64(video.TickNum) / float64(video.TickDen)
	}
	eligible := func(pts int64) bool { return pts >= video.FirstPTS && relative(pts) <= to }
	scanCtx, cancel := context.WithTimeout(ctx, matteSeekTimeout)
	defer cancel()
	for _, seek := range matteEndpointSeeks(video, earlier, to) {
		args := append([]string{"-xerror"}, detectFrameInput(file, seek)...)
		args = append(args, "-vf", filter, "-fps_mode", "passthrough", "-f", "null", "-")
		if err := tools.Run(scanCtx, work, args, log, nil); err != nil {
			if scanCtx.Err() != nil {
				return 0, false, fmt.Errorf("scan matte endpoint: %w", scanCtx.Err())
			}
			return 0, false, err
		}
		pts, ok, err := readFramePTSTicks(log, video, true, eligible)
		if err != nil {
			return 0, false, err
		}
		if !ok {
			continue
		}
		at := relative(pts)
		// Seek just before the observed tick so formatting the seek time cannot skip it.
		jpegFilter := fmt.Sprintf("%strim=start_pts=%d:end_pts=%d,%s", timeBase, pts, pts+1, detectFrameFilter)
		args = append([]string{"-xerror"}, detectFrameInput(file, max(seek, at-1e-6))...)
		args = append(args, "-frames:v", "1", "-vf", jpegFilter, "-update", "1", img)
		if err := tools.Run(scanCtx, work, args, log, nil); err != nil {
			return 0, false, err
		}
		got, ok, err := readFramePTSTicks(log, video, false, nil)
		if err != nil {
			return 0, false, err
		}
		if !ok || got != pts {
			return 0, false, fmt.Errorf("ffmpeg did not extract the observed matte endpoint")
		}
		return at, true, nil
	}
	return 0, false, nil
}

func matteEndpointSeeks(video *ffmpeg.VideoStream, earlier, to float64) []float64 {
	earlier = max(earlier, to-maxTrackGapSeconds)
	near := earlier
	if video.RateNum > 0 && video.RateDen > 0 {
		near = max(near, to-2*float64(video.RateDen)/float64(video.RateNum))
	}
	seeks := []float64{near}
	if earlier < near {
		seeks = append(seeks, earlier)
	}
	return seeks
}

func knownDetectionClock(video *ffmpeg.VideoStream) bool {
	if !video.FirstPTSKnown || video.TickNum <= 0 || video.TickDen <= 0 {
		return false
	}
	base := float64(video.TickNum) / float64(video.TickDen)
	return math.Abs(float64(video.FirstPTS)*base-video.StartTime) < 1e-6
}

// readFramePTSTicks reads the first or last selected image timestamp at the verified source time base.
func readFramePTSTicks(path string, video *ffmpeg.VideoStream, last bool, eligible func(int64) bool) (int64, bool, error) {
	log, err := os.Open(path)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = log.Close() }()
	timeBase := fmt.Sprintf("config in time_base: %d/%d,", video.TickNum, video.TickDen)
	scan := bufio.NewScanner(log)
	var pts int64
	var haveClock, found bool
	for scan.Scan() {
		line := scan.Text()
		if !strings.Contains(line, "showinfo") {
			continue
		}
		if strings.Contains(line, "config in time_base:") {
			if !strings.Contains(line, timeBase) {
				return 0, false, fmt.Errorf("ffmpeg reported an unexpected frame time base")
			}
			haveClock = true
		}
		if !strings.Contains(line, " n:") {
			continue
		}
		match := framePTSTicks.FindStringSubmatch(line)
		if !haveClock || match == nil {
			return 0, false, fmt.Errorf("ffmpeg reported a frame without a readable timestamp")
		}
		tick, err := strconv.ParseInt(match[1], 10, 64)
		if err != nil {
			return 0, false, fmt.Errorf("parse ffmpeg frame timestamp: %w", err)
		}
		if eligible == nil || eligible(tick) {
			pts, found = tick, true
			if !last {
				return pts, true, nil
			}
		}
	}
	if err := scan.Err(); err != nil {
		return 0, false, err
	}
	if !haveClock {
		return 0, false, fmt.Errorf("ffmpeg did not report the frame time base")
	}
	return pts, found, nil
}

const openVINOCode = `import json, sys, threading
import cv2
import numpy as np
from openvino import Core
try:
    from openvino import AsyncInferQueue
except ImportError:
    from openvino.runtime import AsyncInferQueue

model_path, mode, threshold, classes_json, *images = sys.argv[1:]
threshold = float(threshold)
classes = json.loads(classes_json)
class_by_id = {item["id"]: item["name"] for item in classes}
if mode not in ("coco6", "ssd7"):
    raise ValueError("unsupported output format")
core = Core()
# Frames are read one after another and the model runs on several at once.
config = {"PERFORMANCE_HINT": "THROUGHPUT"}

class Pass:
    def __init__(self, model, small_only=False):
        self.net = core.compile_model(model, "CPU", config)
        shape = list(self.net.input(0).shape)
        self.height, self.width = int(shape[-2]), int(shape[-1])
        if self.height <= 0 or self.width <= 0:
            raise ValueError("model input must have fixed image dimensions")
        self.small_only = small_only
        self.queue = AsyncInferQueue(self.net)
        self.queue.set_callback(self.keep)

    # Each output is filtered when its request finishes, so only the requests in flight hold a whole output.
    def keep(self, request, index):
        finish(index, self.small_only, self.select(request.get_output_tensor(0).data))

    def start(self, index, image):
        resized = cv2.resize(image, (self.width, self.height), interpolation=cv2.INTER_LINEAR)
        if mode == "coco6":
            tensor = cv2.cvtColor(resized, cv2.COLOR_BGR2RGB).astype(np.float32) / 255.0
            tensor = tensor.transpose(2, 0, 1)[None, ...]
        else:
            tensor = resized.transpose(2, 0, 1)[None, ...]
        self.queue.start_async({0: tensor}, index)

    def select(self, output):
        found = []
        for row in output.reshape((-1, output.shape[-1])):
            if mode == "coco6":
                x1, y1, x2, y2, score, cls = map(float, row)
                x1, x2, y1, y2 = x1 / self.width, x2 / self.width, y1 / self.height, y2 / self.height
            else:
                _, cls, score, x1, y1, x2, y2 = map(float, row)
            cls = int(cls)
            if score < threshold or cls not in class_by_id:
                continue
            box = [min(1.0, max(0.0, value)) for value in (x1, y1, x2, y2)]
            if box[2] <= box[0] or box[3] <= box[1]:
                continue
            if self.small_only and ((box[2] - box[0]) * self.width > SMALL_BOX or (box[3] - box[1]) * self.height > SMALL_BOX):
                continue
            found.append((cls, score, box))
        return found

own = Pass(core.read_model(model_path))

# The model's own input shrinks a whole frame so far that a small face is only a few pixels and is missed. An ssd7
# model also reads the frame at a larger input that keeps the frame's shape. That pass keeps no large boxes: the
# model's own input finds those, and a large box from the enlarged pass is usually not a face.
LARGE_SIDE = 1024
SMALL_BOX = 96  # pixels of the larger input
large = {}

def large_pass(frame_width, frame_height):
    key = (frame_width, frame_height)
    if key not in large:
        large[key] = None
        scale = min(1.0, LARGE_SIDE / max(frame_width, frame_height))
        large_width = max(32, int(round(frame_width * scale / 32)) * 32)
        large_height = max(32, int(round(frame_height * scale / 32)) * 32)
        if mode == "ssd7" and large_width * large_height >= 2 * own.width * own.height:
            try:
                model = core.read_model(model_path)
                model.reshape([1, 3, large_height, large_width])
                large[key] = Pass(model, small_only=True)
            except Exception:
                pass  # the model has a fixed input: only its own size is read
    return large[key]

def overlap(a, b):
    shared = max(0.0, min(a[2], b[2]) - max(a[0], b[0])) * max(0.0, min(a[3], b[3]) - max(a[1], b[1]))
    return shared / ((a[2] - a[0]) * (a[3] - a[1]) + (b[2] - b[0]) * (b[3] - b[1]) - shared)

passes = {}    # frame index -> how many passes read it
finished = {}  # frame index -> the boxes of each pass that has finished, by its small_only, until every pass has
selected = {}  # frame index -> the objects to report
lock = threading.Lock()

# The passes of one frame are merged as soon as the last of them finishes, so waiting boxes stay few. The limit counts
# the objects left after boxes on the same object are merged. Of two equal scores the model's own input comes first,
# whichever pass finished first, so the same frame always gives the same boxes.
def finish(index, small_only, boxes):
    with lock:
        finished.setdefault(index, {})[small_only] = boxes
        if len(finished[index]) < passes[index]:
            return
        merge = passes[index] > 1
        parts = finished.pop(index)
        candidates = parts[False] + parts.get(True, [])
    if merge:
        candidates.sort(key=lambda item: -item[1])
    found = []
    for cls, score, box in candidates:
        if merge and any(item["class_id"] == cls and overlap(item["box"], box) > 0.45 for item in found):
            continue
        if len(found) >= 100:
            raise ValueError("model returned more than 100 selected objects in one frame")
        found.append({"class": class_by_id[cls], "class_id": cls, "confidence": score, "box": box})
    selected[index] = found

for index, path in enumerate(images):
    image = cv2.imread(path, cv2.IMREAD_COLOR)
    if image is None:
        raise RuntimeError("cannot read a sampled frame")
    extra = large_pass(image.shape[1], image.shape[0])
    passes[index] = 1 if extra is None else 2
    own.start(index, image)
    if extra is not None:
        extra.start(index, image)
own.queue.wait_all()
for extra in large.values():
    if extra is not None:
        extra.queue.wait_all()

all_objects = [selected[index] for index in range(len(images))]
print(json.dumps(all_objects, separators=(",", ":")))
`
