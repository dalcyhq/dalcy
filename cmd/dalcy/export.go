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
	"github.com/dalcyhq/dalcy/internal/project"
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
	if err := a.protectInputs(tl, file); err != nil {
		return a.fail(exitProject, "export", err)
	}
	if err := publish(file, append(data, '\n'), a.force); err != nil {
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

// protectInputs refuses an output file that is the project file or a file the project reads or writes: a media file,
// lookup table, font file, caption file or the render output. Files are compared by identity, so a link or another
// spelling of the same path is caught.
func (a *app) protectInputs(tl *project.Timeline, file string) error {
	target, err := os.Stat(file)
	if err != nil {
		return nil
	}
	inputs := []string{a.project, tl.Output.File}
	if tl.Captions != nil {
		inputs = append(inputs, tl.Captions.File)
	}
	grades := func(gs []project.Grade) {
		for _, g := range gs {
			inputs = append(inputs, g.LUT)
		}
	}
	for _, c := range tl.Clips() {
		inputs = append(inputs, c.File, c.Font)
		grades(c.Grades)
	}
	for _, s := range tl.Steps {
		if s.Layer == nil {
			continue
		}
		for _, e := range s.Layer.Effects {
			inputs = append(inputs, e.LUT)
		}
	}
	for _, in := range inputs {
		if in == "" {
			continue
		}
		if !filepath.IsAbs(in) && in != a.project {
			in = filepath.Join(tl.Dir, in)
		}
		if info, err := os.Stat(in); err == nil && os.SameFile(target, info) {
			return fmt.Errorf("%s is a file of the project; choose another output", file)
		}
	}
	return nil
}

// publish writes data to file by way of a temporary file in the same directory, so that a failed write leaves an
// earlier file as it was. Without replace, an existing file stops it.
func publish(file string, data []byte, replace bool) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".otio-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o644)
	}
	if err != nil {
		return err
	}
	if replace {
		return os.Rename(f.Name(), file)
	}
	return os.Link(f.Name(), file)
}
