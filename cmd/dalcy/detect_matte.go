package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

const (
	maxMatteFrames      = 30000
	maxMatteCommands    = 200000
	maxMatteDimension   = 3840
	maxMattePixels      = uint64(8_000_000_000)
	maxMatteBytes       = int64(512 << 20)
	defaultMattePadding = 0.25
	maxMattePadding     = 1.0
	matteCutTolerance   = 0.002 // how far from a matte frame, in frames, a cut still lies on it
)

type trackObservation struct {
	at  float64
	box [4]float64
}

type matteCoverage struct {
	Complete                    bool           `json:"complete"`
	FrameCount                  int            `json:"frame_count"`
	FrameRateNum                int            `json:"frame_rate_num"`
	FrameRateDen                int            `json:"frame_rate_den"`
	DurationSeconds             float64        `json:"duration_s"`
	RasterDuration              float64        `json:"raster_duration_s"`
	SourceVFR                   bool           `json:"source_variable_frame_rate"`
	TimingNote                  string         `json:"timing_note,omitempty"`
	CoveredFrames               int            `json:"frames_with_a_box"`
	UncoveredRanges             []emptyRange   `json:"uncovered_ranges"`
	UncertainRanges             []emptyRange   `json:"uncertain_ranges"`
	Warning                     string         `json:"warning"`
	TrackConfidenceGate         *float64       `json:"track_confidence_gate,omitempty"`
	TrackConfidenceGateRule     string         `json:"track_confidence_gate_rule,omitempty"`
	SampledDetectionsBeforeGate *int           `json:"sampled_detections_before_gate,omitempty"`
	SampledDetectionsUsed       *int           `json:"sampled_detections_used,omitempty"`
	Sampling                    *matteSampling `json:"sampling,omitempty"`
}

// writeDetectionMatte writes a grayscale box matte from the sampled tracks. It interpolates between nearby
// observations of one track, keeps observed boxes on their nearest raster frame, and leaves other frames black.
func writeDetectionMatte(ctx context.Context, tools *ffmpeg.Tools, video *ffmpeg.VideoStream, samples []detectSample,
	from, to, every float64, output string, padding float64, work string) (*matteCoverage, error) {
	return writeDetectionMatteWithin(ctx, tools, video, samples, from, to, every, detectionTrackGap(every), nil, 0, output, padding, work)
}

// writeDetectionMatteWithin is writeDetectionMatte with the longest gap it interpolates across given in seconds. No track may go across
// one of the cuts. A track is held up to the cuts next to it, or to the ends of the range, when it has a box within hold seconds
// of them.
func writeDetectionMatteWithin(ctx context.Context, tools *ffmpeg.Tools, video *ffmpeg.VideoStream, samples []detectSample,
	from, to, every, maxBridge float64, cuts []float64, hold float64, output string, padding float64, work string) (*matteCoverage, error) {
	if video == nil || video.RateNum <= 0 || video.RateDen <= 0 {
		return nil, fmt.Errorf("a moving matte needs a video with a known nominal frame rate")
	}
	if !validMatteOutput(output) {
		return nil, fmt.Errorf("--matte-out must be a new .mkv file under analysis/")
	}
	if math.IsNaN(padding) || math.IsInf(padding, 0) || padding < 0 || padding > maxMattePadding {
		return nil, fmt.Errorf("--matte-padding must be from 0 to %g", maxMattePadding)
	}
	duration := to - from
	if duration <= 0 || math.IsInf(duration, 0) || math.IsNaN(duration) {
		return nil, fmt.Errorf("matte duration must be positive")
	}
	rate := float64(video.RateNum) / float64(video.RateDen)
	framesFloat := math.Ceil(duration * rate)
	if framesFloat < 1 || framesFloat > maxMatteFrames {
		return nil, fmt.Errorf("matte range needs more than %d frames; shorten the range", maxMatteFrames)
	}
	frames := int(framesFloat)
	width, height := video.DisplaySize()
	if width < 1 || height < 1 || width > maxMatteDimension || height > maxMatteDimension {
		return nil, fmt.Errorf("matte dimensions must fit within %d by %d", maxMatteDimension, maxMatteDimension)
	}
	if uint64(frames)*uint64(width)*uint64(height) > maxMattePixels {
		return nil, fmt.Errorf("matte would process more than %d pixels; shorten the range or lower the output size", maxMattePixels)
	}
	if len(samples) == 0 {
		return nil, fmt.Errorf("matte has no sampled frames")
	}
	observations := make(map[int][]trackObservation)
	for _, sample := range samples {
		for _, object := range sample.Objects {
			if object.TrackID <= 0 || !validNormalizedBox(object.Box) {
				continue
			}
			observations[object.TrackID] = append(observations[object.TrackID], trackObservation{at: sample.At - from, box: object.Box})
		}
	}
	trackIDs := make([]int, 0, len(observations))
	for id, points := range observations {
		sort.Slice(points, func(i, j int) bool { return points[i].at < points[j].at })
		observations[id] = points
		trackIDs = append(trackIDs, id)
	}
	sort.Ints(trackIDs)
	if len(trackIDs) == 0 {
		return nil, fmt.Errorf("no objects were detected, so no matte was written")
	}
	commands, err := os.CreateTemp(work, "matte-sendcmd-*.txt")
	if err != nil {
		return nil, err
	}
	commandPath := commands.Name()
	defer func() { _ = os.Remove(commandPath) }()
	var body strings.Builder
	// FFmpeg keeps a box where the last command put it, so only a change is written.
	written := make(map[int][4]int, len(trackIDs))
	commandCount := 0
	coverage := &matteCoverage{FrameCount: frames, FrameRateNum: video.RateNum, FrameRateDen: video.RateDen,
		DurationSeconds: duration, RasterDuration: float64(frames) * float64(video.RateDen) / float64(video.RateNum),
		SourceVFR:       !video.ConstantRate,
		Warning:         "A lit matte pixel means only that a detector box was drawn. It does not prove the face is covered. Interpolated gaps are uncertain; black intervals are uncovered.",
		UncoveredRanges: make([]emptyRange, 0), UncertainRanges: make([]emptyRange, 0)}
	if coverage.SourceVFR {
		coverage.TimingNote = fmt.Sprintf("The source is variable-frame-rate. The matte uses a constant %.6g fps grid starting at --from; detector boxes use source presentation timestamps relative to the first frame, and rendering resamples the grid by time.", rate)
	}
	uncertainThreshold := every * 1.5
	// Past the last sample nothing is known of another shot, so only the cuts before it count.
	last := samples[len(samples)-1].At
	var shotCuts []float64
	for _, cut := range cuts {
		if cut > from+1e-6 && cut <= last+1e-6 {
			shotCuts = append(shotCuts, cut-from)
		}
	}
	shots := make(map[int]matteShot, len(trackIDs))
	for _, id := range trackIDs {
		points := observations[id]
		shot := matteShotOf(points, shotCuts, rate, duration, hold)
		shots[id] = shot
		// A hold is uncertain when it is long or when a sample between after and before did not find the track.
		held := func(start, end, after, before float64) {
			missed := slices.ContainsFunc(samples, func(s detectSample) bool { return s.At-from > after && s.At-from < before })
			if missed || end-start > uncertainThreshold {
				coverage.UncertainRanges = append(coverage.UncertainRanges, emptyRange{From: from + start, To: from + end,
					Reason: "a box was held up to a cut or to an end of the range across a missed detector sample; inspect this interval"})
			}
		}
		if shot.holdsFirst {
			held(shot.from, points[0].at, shot.from-1e-6, points[0].at-1e-6)
		}
		if shot.holdsLast {
			final := points[len(points)-1].at
			before := shot.to - 1e-6 // the frame at a cut belongs to the next shot
			if shot.end == math.MaxInt {
				before = shot.to + 1e-6
			}
			held(final, shot.to, final+1e-6, before)
		}
		for i := 1; i < len(points); i++ {
			gap := points[i].at - points[i-1].at
			if gap > uncertainThreshold && gap <= maxBridge {
				coverage.UncertainRanges = append(coverage.UncertainRanges, emptyRange{
					From:   from + points[i-1].at,
					To:     min(to, from+points[i].at),
					Reason: "box positions were interpolated across a missed detector sample; inspect this interval",
				})
			}
		}
	}
	// The frames after the last sample hold its boxes when it is the last frame before to.
	holds := matteEndsAt(last, to, 1/rate)
	// The first sample's boxes start the matte when from lies between two frames of the source.
	begin := samples[0].At - from
	startsBetween := begin < 1/rate
	uncoveredStart := -1
	closeUncovered := func(end int) {
		if uncoveredStart < 0 {
			return
		}
		coverage.UncoveredRanges = append(coverage.UncoveredRanges, emptyRange{
			From:   from + float64(uncoveredStart)*float64(video.RateDen)/float64(video.RateNum),
			To:     min(to, from+float64(end)*float64(video.RateDen)/float64(video.RateNum)),
			Reason: "no tracked detection box was drawn; this interval is uncovered",
		})
		uncoveredStart = -1
	}
	for frame := 0; frame < frames; frame++ {
		if err := ctx.Err(); err != nil {
			_ = commands.Close()
			return nil, err
		}
		t := float64(frame) * float64(video.RateDen) / float64(video.RateNum)
		covered := false
		for _, id := range trackIDs {
			points := observations[id]
			box, ok := matteBoxAt(points, t, rate, duration, maxBridge)
			shot, first, final := shots[id], points[0], points[len(points)-1]
			switch {
			case frame < shot.first || frame >= shot.end:
				ok = false
			case ok:
			case shot.holdsFirst && t < first.at, startsBetween && t < begin && first.at == begin:
				box, ok = first.box, true
			case shot.holdsLast && t > final.at, holds && t > last-from && final.at == last-from:
				box, ok = final.box, true
			}
			x, y, w, h := inactiveMatteBox(width, height)
			if ok {
				x, y, w, h = boxPixels(box, padding, width, height)
				covered = covered || w > 0 && h > 0
			}
			next := [4]int{x, y, w, h}
			previous, known := written[id]
			written[id] = next
			for field, name := range [...]string{"x", "y", "w", "h"} {
				if known && previous[field] == next[field] {
					continue
				}
				commandCount++
				fmt.Fprintf(&body, "%.9f drawbox@box%d %s %d;\n", t, id, name, next[field])
			}
		}
		if commandCount > maxMatteCommands {
			_ = commands.Close()
			return nil, fmt.Errorf("matte would need more than %d box updates; reduce the range or number of tracks", maxMatteCommands)
		}
		if covered {
			coverage.CoveredFrames++
			closeUncovered(frame)
		} else if uncoveredStart < 0 {
			uncoveredStart = frame
		}
	}
	closeUncovered(frames)
	if _, err := commands.WriteString(body.String()); err != nil {
		_ = commands.Close()
		return nil, err
	}
	if err := commands.Close(); err != nil {
		return nil, err
	}
	// The source runs one frame longer than the matte, as FFmpeg rounds its length to frames; the output stops at the count.
	filters := []string{fmt.Sprintf("color=c=black:s=%dx%d:r=%d/%d:d=%.9f,format=gray,sendcmd=f='%s'",
		width, height, video.RateNum, video.RateDen, float64(frames+1)/rate, escapeFilterPath(commandPath))}
	for _, id := range trackIDs {
		obs := observations[id]
		box, ok := matteBoxAt(obs, 0, rate, duration, maxBridge)
		x, y, w, h := inactiveMatteBox(width, height)
		if ok {
			x, y, w, h = boxPixels(box, padding, width, height)
		}
		filters = append(filters, fmt.Sprintf("drawbox@box%d=x=%d:y=%d:w=%d:h=%d:color=white:t=fill", id, x, y, w, h))
	}
	graph := strings.Join(filters, ",") + "[out]"
	tmpOutput := filepath.Join(work, "matte-output.mkv")
	if err := writeMatteFFmpeg(ctx, tools.FFmpeg, work, graph, frames, tmpOutput); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errMatteOutputTooLarge) {
			return nil, fmt.Errorf("matte output would exceed %d bytes; shorten the range", maxMatteBytes)
		}
		return nil, fmt.Errorf("ffmpeg could not write the matte: %w", err)
	}
	fileInfo, err := os.Stat(tmpOutput)
	if err != nil {
		return nil, err
	}
	if fileInfo.Size() > maxMatteBytes {
		return nil, fmt.Errorf("matte is larger than %d bytes; shorten the range", maxMatteBytes)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(output); err == nil {
		return nil, fmt.Errorf("matte output already exists")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.Rename(tmpOutput, output); err != nil {
		return nil, err
	}
	return coverage, nil
}

// inactiveMatteBox disables a drawbox without using zero dimensions: FFmpeg treats a zero width or height as the
// full input dimension. Positioning a one-pixel box just beyond the frame keeps it from painting any pixels.
func inactiveMatteBox(width, height int) (x, y, w, h int) {
	return width, height, 1, 1
}

func validMatteOutput(output string) bool {
	if output == "" || filepath.IsAbs(output) || !filepath.IsLocal(output) || filepath.Clean(output) != output || strings.Contains(output, `\`) {
		return false
	}
	return strings.HasPrefix(output, "analysis/") && strings.HasSuffix(strings.ToLower(output), ".mkv")
}

func validNormalizedBox(box [4]float64) bool {
	for _, value := range box {
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
			return false
		}
	}
	return box[2] > box[0] && box[3] > box[1]
}

// matteShot is the shot a track lies in, bounded by the cuts next to it: its frames from first up to end, with those it
// shares with the shots next to it, and the times of the two cuts. Without a cut on one side, the shot goes on to that end of
// the matte. The first box is held back to from and the last box up to to when that is near enough.
type matteShot struct {
	first, end            int
	from, to              float64
	holdsFirst, holdsLast bool
}

// matteShotOf finds the shot of a track that crosses no cut. The cuts are in time order.
// A cut goes to the matte frame nearest to it, as observations do in matteBoxAt and frames do in a render. The first frame at
// or after the cut would come late in a program more often, above all for a 23.976 fps source at 24 fps. A cut between two
// matte frames can still show in a program one frame before or after the matte's, so the frames on both sides of it hold the
// boxes of both shots.
func matteShotOf(points []trackObservation, cuts []float64, rate, duration, hold float64) matteShot {
	first, last := points[0].at, points[len(points)-1].at
	shot := matteShot{end: math.MaxInt, to: duration, holdsFirst: first <= hold+1e-9, holdsLast: duration-last <= hold+1e-9}
	for _, cut := range cuts {
		frame, shared := int(math.Round(cut*rate)), 1
		if math.Abs(cut*rate-float64(frame)) <= matteCutTolerance {
			shared = 0
		}
		if cut <= first+1e-6 {
			shot.first, shot.from, shot.holdsFirst = frame-shared, cut, first-cut <= hold+1e-9
		} else if cut > last+1e-6 {
			shot.end, shot.to, shot.holdsLast = frame+shared, cut, cut-last <= hold+1e-9
			break
		}
	}
	return shot
}

func matteBoxAt(points []trackObservation, at, rate, duration, maxGap float64) ([4]float64, bool) {
	if len(points) != 1 {
		if box, ok := boxAt(points, at, maxGap); ok {
			return box, true
		}
	}
	// The observed box can occupy its nearest frame even when interpolation has no observations on both sides.
	frame := math.Round(at * rate)
	next := sort.Search(len(points), func(i int) bool { return points[i].at >= at })
	var box [4]float64
	closest := math.Inf(1)
	for _, i := range [...]int{next - 1, next} {
		if i < 0 || i >= len(points) {
			continue
		}
		point := points[i]
		if point.at < 0 || point.at >= duration || math.Round(point.at*rate) != frame {
			continue
		}
		if distance := math.Abs(point.at - at); distance < closest {
			closest, box = distance, point.box
		}
	}
	return box, !math.IsInf(closest, 1)
}

func boxAt(points []trackObservation, at, maxGap float64) ([4]float64, bool) {
	if len(points) == 0 {
		return [4]float64{}, false
	}
	index := sort.Search(len(points), func(i int) bool { return points[i].at >= at })
	if index < len(points) && math.Abs(points[index].at-at) < 1e-6 {
		return points[index].box, true
	}
	if index == 0 || index == len(points) {
		return [4]float64{}, false
	}
	left, right := points[index-1], points[index]
	span := right.at - left.at
	if span <= 0 || span > maxGap || at-left.at > maxGap || right.at-at > maxGap {
		return [4]float64{}, false
	}
	u := (at - left.at) / span
	var box [4]float64
	for i := range box {
		box[i] = left.box[i] + (right.box[i]-left.box[i])*u
	}
	return box, true
}

func paddedBox(box [4]float64, fraction float64) [4]float64 {
	width, height := box[2]-box[0], box[3]-box[1]
	box[0] = max(0, box[0]-width*fraction)
	box[1] = max(0, box[1]-height*fraction)
	box[2] = min(1, box[2]+width*fraction)
	box[3] = min(1, box[3]+height*fraction)
	return box
}

func boxPixels(box [4]float64, padding float64, width, height int) (x, y, w, h int) {
	box = paddedBox(box, padding)
	x1 := max(0, min(int(math.Floor(box[0]*float64(width))), width))
	y1 := max(0, min(int(math.Floor(box[1]*float64(height))), height))
	x2 := max(0, min(int(math.Ceil(box[2]*float64(width))), width))
	y2 := max(0, min(int(math.Ceil(box[3]*float64(height))), height))
	return x1, y1, max(x2-x1, 0), max(y2-y1, 0)
}

var errMatteOutputTooLarge = fmt.Errorf("matte output exceeds size limit")

type cappedWriter struct {
	writer io.Writer
	left   int64
	err    error
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) <= w.left {
		n, err := w.writer.Write(p)
		w.left -= int64(n)
		return n, err
	}
	n, err := w.writer.Write(p[:w.left])
	w.left -= int64(n)
	if err != nil {
		return n, err
	}
	w.err = errMatteOutputTooLarge
	return n, w.err
}

func writeMatteFFmpeg(ctx context.Context, ffmpegPath, work, graph string, frames int, output string) error {
	file, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	succeeded := false
	defer func() {
		_ = file.Close()
		if !succeeded {
			_ = os.Remove(output)
		}
	}()
	log, err := os.Create(filepath.Join(work, "matte-ffmpeg.log"))
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	cmd := exec.CommandContext(ctx, ffmpegPath, "-hide_banner", "-loglevel", "error", "-nostdin",
		"-filter_complex", graph, "-map", "[out]", "-frames:v", fmt.Sprint(frames), "-an",
		"-c:v", "ffv1", "-level", "3", "-pix_fmt", "gray", "-f", "matroska", "pipe:1")
	cmd.Dir = work
	limited := &cappedWriter{writer: file, left: maxMatteBytes}
	cmd.Stdout = limited
	cmd.Stderr = log
	if err := ffmpeg.Run(cmd); err != nil {
		if errors.Is(limited.err, errMatteOutputTooLarge) {
			return errMatteOutputTooLarge
		}
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	succeeded = true
	return nil
}

func escapeFilterPath(path string) string {
	return strings.NewReplacer("\\", "\\\\", "'", "\\'", ":", "\\:", ",", "\\,", "[", "\\[", "]", "\\]").Replace(path)
}
