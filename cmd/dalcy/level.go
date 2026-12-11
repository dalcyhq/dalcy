package main

import (
	"context"
	"fmt"
	"math"
	"os"

	"github.com/dalcyhq/dalcy/internal/inspect"
	"github.com/dalcyhq/dalcy/internal/project"
)

type levelResult struct {
	Angle      float64 `json:"angle_degrees"`
	Confidence float64 `json:"confidence"`
	Status     string  `json:"status"`
	Reason     string  `json:"reason,omitempty"`
	Hint       string  `json:"hint,omitempty"`
}

func (a *app) level(ctx context.Context) int {
	if a.clipID == "" {
		return a.fail(exitProject, "usage", fmt.Errorf("level needs --clip ID"))
	}
	tools, tl, ds, code := a.load(ctx)
	if tl == nil {
		return code
	}
	clip, err := project.LevelSource(tl, a.clipID)
	if err != nil {
		return a.fail(exitProject, "usage", err)
	}
	fps := float64(tl.FPS)
	start := max(0, clip.Info.Video.StartTime-clip.Info.StartTime)
	angle, confidence, reason, err := inspect.Tilt(ctx, *tools, resolve(tl.Dir, clip.File),
		start+float64(clip.In)/fps, start+float64(clip.Out)/fps, a.waterHorizon)
	if err != nil {
		return a.ffmpegFailed(err)
	}
	result := &levelResult{Angle: angle, Confidence: confidence, Status: "planned", Reason: reason}
	switch {
	case reason != "":
		result.Status = "uncertain"
		result.Hint = "Set rotate by hand with a clip.level op."
	case math.Abs(angle) < 0.5:
		result.Status = "already_level"
	}
	if result.Status != "planned" {
		if a.json {
			return a.emit(planResult{Base: tl.Revision, Frames: tl.Frames(), Steps: []planStep{}, Diagnostics: ds, Level: result})
		}
		a.warn(ds)
		a.printLevel(result)
		return exitOK
	}
	src, err := os.ReadFile(a.project)
	if err != nil {
		return a.fail(exitProject, "project_file", err)
	}
	if project.Revision(src) != tl.Revision {
		return a.fail(exitProject, "stale_base", fmt.Errorf("the project changed while estimating tilt"))
	}
	correction := -angle
	return a.publishPlan(ctx, src, []project.Op{{Op: project.OpClipLevel, ID: clip.ID, Rotate: &correction}}, result)
}

func (a *app) printLevel(r *levelResult) {
	fmt.Fprintf(a.stdout, "Tilt %.2f° clockwise (confidence %.2f). ", r.Angle, r.Confidence)
	switch r.Status {
	case "uncertain":
		fmt.Fprintf(a.stdout, "No plan (%s). %s\n", r.Reason, r.Hint)
	case "already_level":
		fmt.Fprintln(a.stdout, "No plan. The picture is already level.")
	default:
		fmt.Fprintln(a.stdout)
	}
}
