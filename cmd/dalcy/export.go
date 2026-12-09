package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dalcyhq/dalcy/internal/otio"
)

type exportResult struct {
	File        string   `json:"file"`
	Tracks      int      `json:"tracks"`
	Clips       int      `json:"clips"`
	Transitions int      `json:"transitions"`
	Warnings    []string `json:"warnings"`
}

// export writes the project as an OpenTimelineIO file, by default `<project name>.otio` beside the project. It
// refuses to replace a file unless --force is given.
func (a *app) export(ctx context.Context, operands []string) int {
	if len(operands) != 1 || operands[0] != "otio" {
		return a.fail(exitProject, "usage", errors.New("export takes the format otio"))
	}
	_, tl, ds, code := a.load(ctx)
	if tl == nil {
		return code
	}
	base := filepath.Base(a.project)
	name := strings.TrimSuffix(strings.TrimSuffix(base, ".yaml"), ".dalcy")
	file, err := filepath.Abs(filepath.Join(a.dir(), cmp.Or(a.output, name+".otio")))
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	timeline, sum, err := otio.Build(tl, name)
	if err != nil {
		return a.fail(exitProject, "export", err)
	}
	data, err := json.MarshalIndent(timeline, "", "  ")
	if err != nil {
		return a.fail(exitProject, "export", err)
	}
	mode := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if a.force {
		mode = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(file, mode, 0o644)
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	_, err = f.Write(append(data, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	res := exportResult{File: file, Tracks: sum.Tracks, Clips: sum.Clips, Transitions: sum.Transitions, Warnings: sum.Warnings}
	if res.Warnings == nil {
		res.Warnings = []string{}
	}
	if a.json {
		return a.emit(res)
	}
	a.warn(ds)
	for _, w := range sum.Warnings {
		fmt.Fprintf(a.stderr, "warning: %s\n", w)
	}
	fmt.Fprintf(a.stdout, "%s: %d tracks, %d clips, %d transitions\n", file, res.Tracks, res.Clips, res.Transitions)
	return exitOK
}
