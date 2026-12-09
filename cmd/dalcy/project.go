package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// workDir is the directory beside the project file that holds dalcy's working files.
const workDir = ".dalcy"

type checkClip struct {
	ID    string `json:"id,omitempty"`
	Path  string `json:"path"`
	Media string `json:"media"`
	In    int    `json:"in_frame"`
	Out   int    `json:"out_frame"`
	Start int    `json:"start_frame"`
	End   int    `json:"end_frame"`
	Audio bool   `json:"audio"`
}

type checkResult struct {
	Project     string               `json:"project"`
	FPS         int                  `json:"fps"`
	Width       int                  `json:"width"`
	Height      int                  `json:"height"`
	Frames      int                  `json:"frames"`
	Clips       []checkClip          `json:"clips"`
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

type renderResult struct {
	Output      string               `json:"output"`
	Graph       string               `json:"graph"`
	Script      string               `json:"script"`
	Log         string               `json:"log"`
	Frames      int                  `json:"frames"`
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

// load reads the project. When the returned timeline is nil, the failure has been reported and code is the exit
// status.
func (a *app) load(ctx context.Context) (*ffmpeg.Tools, *project.Timeline, []project.Diagnostic, int) {
	tools, err := ffmpeg.Find(ctx)
	if err != nil {
		return nil, nil, nil, a.fail(exitFFmpeg, "ffmpeg", err)
	}
	prober := ffmpeg.NewProber(tools, filepath.Join(filepath.Dir(a.project), workDir, "probe"))
	tl, ds, err := project.Load(ctx, a.project, prober)
	if err != nil {
		return nil, nil, nil, a.fail(exitProject, "project_file", err)
	}
	if tl == nil {
		out := make([]diagnostic, len(ds))
		for i, d := range ds {
			out[i] = diagnostic{Diagnostic: d}
		}
		return nil, nil, nil, a.report(exitProject, out)
	}
	if ds == nil {
		ds = []project.Diagnostic{}
	}
	return tools, tl, ds, exitOK
}

func (a *app) check(ctx context.Context) int {
	_, tl, ds, code := a.load(ctx)
	if tl == nil {
		return code
	}
	if a.json {
		res := checkResult{Project: a.project, FPS: tl.FPS, Width: tl.Width, Height: tl.Height, Frames: tl.Frames(), Diagnostics: ds}
		for _, c := range tl.Clips() {
			res.Clips = append(res.Clips, checkClip{
				ID: c.ID, Path: c.Path, Media: c.Media, In: c.In, Out: c.Out, Start: c.Start, End: c.End(), Audio: c.Audio,
			})
		}
		return a.emit(res)
	}
	a.warn(ds)
	fmt.Fprintf(a.stdout, "%s: ok: %s\n", a.project, tl)
	return exitOK
}

func (a *app) warn(ds []project.Diagnostic) {
	for _, d := range ds {
		fmt.Fprintln(a.stderr, d.String())
	}
}

func (a *app) render(ctx context.Context) int {
	tools, tl, ds, code := a.load(ctx)
	if tl == nil {
		return code
	}
	if !a.json {
		a.warn(ds)
	}

	// ffmpeg runs in the project directory, so these names are relative to it.
	graphName := filepath.Join(workDir, "graph.txt")
	plan, err := compile.Build(tl, graphName)
	if err != nil {
		return a.fail(exitProject, "compile", err)
	}
	// The caller may run from another directory, so the paths reported are absolute.
	dir, err := filepath.Abs(tl.Dir)
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	res := renderResult{
		Output:      resolve(dir, tl.Output.File),
		Graph:       filepath.Join(dir, graphName),
		Script:      filepath.Join(dir, workDir, "render.sh"),
		Log:         filepath.Join(dir, workDir, "ffmpeg.log"),
		Frames:      plan.Frames,
		Diagnostics: ds,
	}
	if err := writePlan(plan, tools.FFmpeg, res); err != nil {
		return a.fail(exitProject, "write", err)
	}

	var progress *percent
	var reporter ffmpeg.ProgressReporter
	if !a.json {
		progress = &percent{w: a.stderr, total: plan.Frames, last: -1}
		reporter = progress
	}
	if err := tools.Run(ctx, tl.Dir, plan.Args, res.Log, reporter); err != nil {
		return a.ffmpegFailed(err)
	}
	if a.json {
		return a.emit(res)
	}
	fmt.Fprintf(a.stdout, "%s: %d frames\n%s\n%s\n", res.Output, res.Frames, res.Graph, res.Script)
	return exitOK
}

func writePlan(plan *compile.Plan, ffmpegPath string, res renderResult) error {
	for _, dir := range []string{filepath.Dir(res.Graph), filepath.Dir(res.Output)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("failed to create %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(res.Graph, []byte(plan.Graph), 0o644); err != nil {
		return fmt.Errorf("failed to write the filter graph: %w", err)
	}
	if err := os.WriteFile(res.Script, []byte(plan.Script(ffmpegPath)), 0o755); err != nil {
		return fmt.Errorf("failed to write the render script: %w", err)
	}
	return nil
}

func resolve(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}
