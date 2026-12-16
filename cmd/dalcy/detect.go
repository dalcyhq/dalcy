package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

const maxDetectSamples = 300

var framePTS = regexp.MustCompile(`pts_time:([0-9.+-]+)`)

type detectionClass struct {
	Name string `json:"name"`
	ID   int    `json:"id"`
}

type detection struct {
	Class      string     `json:"class"`
	ClassID    int        `json:"class_id"`
	Confidence float64    `json:"confidence"`
	Box        [4]float64 `json:"box"`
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

func (a *app) detect(ctx context.Context, file string) int {
	classes, err := parseDetectionClasses(a.detectClasses)
	if err != nil {
		return a.fail(exitProject, "usage", err)
	}
	if !validDetectOptions(a.detectFrom, a.detectTo, a.detectEvery, a.detectMin, a.detectConfidence, a.detectFormat) || a.model == "" {
		return a.fail(exitProject, "usage", fmt.Errorf("detect needs a model, a valid time range, positive --every, nonnegative --min, and confidence from 0 to 1"))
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
	for i := 0; i < count; i++ {
		if err := ctx.Err(); err != nil {
			return a.fail(exitFFmpeg, "cancelled", err)
		}
		at := min(a.detectFrom+float64(i)*a.detectEvery, a.detectTo)
		img := filepath.Join(work, fmt.Sprintf("frame-%03d.jpg", i))
		log := filepath.Join(work, fmt.Sprintf("ffmpeg-%03d.log", i))
		args := []string{"-hide_banner", "-loglevel", "info", "-nostdin", "-y", "-ss", strconv.FormatFloat(at, 'f', 6, 64), "-copyts", "-i", abs,
			"-map", "0:v:0", "-frames:v", "1", "-vf", "scale=1280:720:force_original_aspect_ratio=decrease,showinfo", "-update", "1", img}
		if err := tools.Run(ctx, work, args, log, nil); err != nil {
			if ctx.Err() != nil {
				return a.fail(exitFFmpeg, "cancelled", ctx.Err())
			}
			return a.ffmpegFailed(err)
		}
		pts, err := readFramePTS(log)
		if err != nil {
			return a.fail(exitFFmpeg, "frame", err)
		}
		pts -= info.Video.StartTime
		if pts < a.detectFrom || pts > a.detectTo || (len(samples) > 0 && pts <= samples[len(samples)-1].At) {
			continue
		}
		images = append(images, img)
		samples = append(samples, detectSample{At: pts, Objects: []detection{}})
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
		samples[i].Objects = objects[i]
	}
	classesPresent := make([]string, len(classes))
	for i, class := range classes {
		classesPresent[i] = class.Name
	}
	result := map[string]any{
		"file":  file,
		"range": map[string]float64{"from": a.detectFrom, "to": a.detectTo},
		"model": filepath.Base(model), "format": a.detectFormat, "classes": classesPresent,
		"sample_every_s": a.detectEvery, "samples": samples,
		"suggested_empty_ranges": emptyRanges(samples, a.detectMin),
		"warning":                "Ranges only cover sampled timestamps. A person or object can appear between samples or be missed by the selected model. Review every suggested range with dalcy sheet or still before editing.",
	}
	return a.emit(result)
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
		return 0, fmt.Errorf("ffmpeg did not report the selected frame timestamp")
	}
	pts, err := strconv.ParseFloat(string(matches[0][1]), 64)
	if err != nil || math.IsNaN(pts) || math.IsInf(pts, 0) {
		return 0, fmt.Errorf("ffmpeg reported an invalid frame timestamp")
	}
	return pts, nil
}

const openVINOCode = `import json, sys
import cv2
import numpy as np
from openvino import Core

model_path, mode, threshold, classes_json, *images = sys.argv[1:]
threshold = float(threshold)
classes = json.loads(classes_json)
class_by_id = {item["id"]: item["name"] for item in classes}
compiled = Core().compile_model(Core().read_model(model_path), "CPU")
shape = list(compiled.input(0).shape)
height, width = int(shape[-2]), int(shape[-1])
if height <= 0 or width <= 0:
    raise ValueError("model input must have fixed image dimensions")
all_objects = []
for path in images:
    image = cv2.imread(path, cv2.IMREAD_COLOR)
    if image is None:
        raise RuntimeError("cannot read a sampled frame")
    if mode == "coco6":
        resized = cv2.resize(image, (width, height), interpolation=cv2.INTER_LINEAR)
        tensor = cv2.cvtColor(resized, cv2.COLOR_BGR2RGB).astype(np.float32) / 255.0
        tensor = tensor.transpose(2, 0, 1)[None, ...]
    elif mode == "ssd7":
        resized = cv2.resize(image, (width, height), interpolation=cv2.INTER_LINEAR)
        tensor = resized.transpose(2, 0, 1)[None, ...]
    else:
        raise ValueError("unsupported output format")
    output = compiled([tensor])[compiled.output(0)]
    rows = output.reshape((-1, output.shape[-1]))
    found = []
    for row in rows:
        if mode == "coco6":
            x1, y1, x2, y2, score, cls = map(float, row)
        else:
            _, cls, score, x1, y1, x2, y2 = map(float, row)
            x1, x2, y1, y2 = x1 * width, x2 * width, y1 * height, y2 * height
        cls = int(cls)
        if score < threshold or cls not in class_by_id:
            continue
        found.append({"class": class_by_id[cls], "class_id": cls, "confidence": score,
            "box": [max(0.0, x1 / width), max(0.0, y1 / height), min(1.0, x2 / width), min(1.0, y2 / height)]})
    all_objects.append(found)
print(json.dumps(all_objects, separators=(",", ":")))
`
