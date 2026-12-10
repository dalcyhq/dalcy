package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/goccy/go-yaml"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// initProject writes a starter project for the media in a directory. operands[0] is the directory, and the rest are
// files in it, in clip order.
func (a *app) initProject(ctx context.Context, operands []string) int {
	dir := "."
	if len(operands) > 0 {
		dir, operands = operands[0], operands[1:]
	}
	tools, err := ffmpeg.Find(ctx)
	if err != nil {
		return a.fail(exitFFmpeg, "ffmpeg", err)
	}
	target := filepath.Join(dir, project.DefaultFile)
	if _, err := os.Stat(target); err == nil && !a.force {
		return a.fail(exitProject, "exists", fmt.Errorf("%s exists; use --force to replace it and renumber its clips", target))
	}
	prober := ffmpeg.NewProber(tools, filepath.Join(dir, workDir, "probe"))
	data, clips, err := project.Starter(ctx, prober, dir, operands, a.size, a.output, a.previousOutput(target))
	if err != nil {
		return a.fail(exitProject, project.CodeMediaFile, err)
	}
	// The starter is validated from a file of its own, which then becomes the project: a concurrent init cannot
	// change what was checked, and the project file is never written in place.
	tmp, err := os.CreateTemp(dir, ".init-*.yaml")
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	tl, ds, err := project.LoadIn(ctx, tmp.Name(), dir, prober)
	if err != nil {
		return a.fail(exitProject, "project_file", err)
	}
	if tl == nil {
		out := make([]diagnostic, len(ds))
		for i, d := range ds {
			// The temporary file is gone when init exits, so the diagnostics name the project it would have written.
			d.File = target
			out[i] = diagnostic{Diagnostic: d}
		}
		return a.report(exitProject, out)
	}
	if a.force {
		err = os.Rename(tmp.Name(), target)
	} else {
		// A hard link fails when the project exists, so two inits never replace one another.
		err = os.Link(tmp.Name(), target)
		if os.IsExist(err) {
			return a.fail(exitProject, "exists", fmt.Errorf("%s exists; use --force to replace it and renumber its clips", target))
		}
	}
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	return a.emit(map[string]any{"project": target, "clips": clips, "frames": tl.Frames()})
}

// previousOutput is the output file of the project at path, which --force replaces; it is empty when there is none.
func (a *app) previousOutput(path string) string {
	data, err := os.ReadFile(path)
	if err != nil || !a.force {
		return ""
	}
	var f struct {
		Output struct {
			File string `yaml:"file"`
		} `yaml:"output"`
	}
	if yaml.Unmarshal(data, &f) != nil {
		return ""
	}
	return f.Output.File
}
