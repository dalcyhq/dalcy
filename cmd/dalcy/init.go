package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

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
	data, clips, err := project.Starter(ctx, prober, dir, operands, a.size)
	if err != nil {
		return a.fail(exitProject, project.CodeMediaFile, err)
	}
	// The starter is loaded as a project would be, and is written only if it is sound.
	scratch := filepath.Join(dir, workDir, "init-check.dalcy.yaml")
	if err := os.MkdirAll(filepath.Dir(scratch), 0o755); err == nil {
		err = os.WriteFile(scratch, data, 0o644)
	}
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	defer func() { _ = os.Remove(scratch) }()
	tl, ds, err := project.LoadIn(ctx, scratch, dir, prober)
	if err != nil {
		return a.fail(exitProject, "project_file", err)
	}
	if tl == nil {
		out := make([]diagnostic, len(ds))
		for i, d := range ds {
			out[i] = diagnostic{Diagnostic: d}
		}
		return a.report(exitProject, out)
	}
	if a.force {
		err = replaceFile(target, data)
		if os.IsNotExist(err) {
			err = os.WriteFile(target, data, 0o644)
		}
	} else if f, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644); e != nil {
		err = e
	} else {
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	return a.emit(map[string]any{"project": target, "clips": clips, "frames": tl.Frames()})
}
