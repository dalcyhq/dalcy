package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// measureLoudness runs the first of the two loudness passes of a project with output.loudness: it plays the whole mix
// through loudnorm to nowhere and returns what it measured. It returns nil with no error when the project asks for no
// loudness, or its mix has no sound to measure. The code is the exit code when it fails.
func (a *app) measureLoudness(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) (*compile.Loudness, int) {
	if tl.Output.Loudness == nil {
		return nil, exitOK
	}
	// Each measurement has a directory of its own, so that a graph and a render, or two edits of the project, do not
	// share a graph or a log.
	if err := os.MkdirAll(filepath.Join(tl.Dir, a.workDir()), 0o755); err != nil {
		return nil, a.fail(exitProject, "write", err)
	}
	dir, err := os.MkdirTemp(filepath.Join(tl.Dir, a.workDir()), "loudness-")
	if err != nil {
		return nil, a.fail(exitProject, "write", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	graphName := filepath.Join(a.workDir(), filepath.Base(dir), "graph.txt")
	logName := filepath.Join(a.workDir(), filepath.Base(dir), "ffmpeg.log")
	plan, err := compile.Build(tl, graphName, compile.Options{MeasureLoudness: true})
	if err != nil {
		return nil, a.fail(exitProject, "compile", err)
	}
	if err := writePlan(plan, filepath.Join(tl.Dir, graphName), filepath.Join(tl.Dir, graphName)); err != nil {
		return nil, a.fail(exitProject, "write", err)
	}
	if err := tools.Run(ctx, tl.Dir, plan.Args, filepath.Join(tl.Dir, logName), nil); err != nil {
		return nil, a.ffmpegFailed(err)
	}
	log, err := os.ReadFile(filepath.Join(tl.Dir, logName))
	if err != nil {
		return nil, a.fail(exitProject, "read", err)
	}
	m, err := compile.ParseLoudness(string(log))
	if err != nil {
		return nil, a.fail(exitFFmpeg, "loudnorm", err)
	}
	// A limiter takes the peaks that the gain would put over the ceiling.
	if m != nil && !tl.Output.Limiter {
		if why := compile.GainError(tl, m); why != "" {
			return nil, a.fail(exitProject, "loudness", errors.New(why))
		}
	}
	return m, exitOK
}
