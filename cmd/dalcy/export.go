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
	// Diagnostics are the project's warnings; Warnings are what the export leaves out.
	Diagnostics []project.Diagnostic `json:"diagnostics"`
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
	file, err := a.exportFile(name)
	if err != nil {
		return a.fail(exitProject, "export", err)
	}
	timeline, sum, err := otio.Build(tl, name)
	if err != nil {
		return a.fail(exitProject, "export", err)
	}
	data, err := json.MarshalIndent(timeline, "", "  ")
	if err != nil {
		return a.fail(exitProject, "export", err)
	}
	replace, err := checkReplaceable(file, a.force)
	if err != nil {
		return a.fail(exitProject, "export", err)
	}
	if err := publish(file, append(data, '\n'), replace); err != nil {
		return a.fail(exitProject, "write", err)
	}
	res := exportResult{File: file, Tracks: sum.Tracks, Clips: sum.Clips, Transitions: sum.Transitions, Warnings: sum.Warnings,
		Diagnostics: ds}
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

// checkReplaceable refuses an output file that already exists, unless force is set and the file is a regular OTIO file
// that dalcy wrote: a JSON document whose top-level object is a Timeline with metadata.dalcy.exporter set to otio.Exporter.
// Any other file stays as it is, whatever it is. It reports whether an existing export is to be replaced; a file that is
// absent now must still be absent when publish links it, even with force.
func checkReplaceable(file string, force bool) (bool, error) {
	info, err := os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !force {
		return false, fmt.Errorf("%s exists; --force replaces a file that an earlier export wrote", file)
	}
	left := fmt.Errorf("%s is not an OTIO file written by dalcy export, so it is left as it is", file)
	// Only a regular file is read: a link, device or pipe is never opened.
	if !info.Mode().IsRegular() {
		return false, left
	}
	f, err := os.Open(file)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	var head struct {
		Schema   string `json:"OTIO_SCHEMA"`
		Metadata struct {
			Dalcy struct {
				Exporter string `json:"exporter"`
			} `json:"dalcy"`
		} `json:"metadata"`
	}
	if err := json.NewDecoder(f).Decode(&head); err != nil || head.Schema != otio.SchemaTimeline || head.Metadata.Dalcy.Exporter != otio.Exporter {
		return false, left
	}
	return true, nil
}

// publish writes data to file by way of a temporary file in the same directory, so that a failed write leaves an
// earlier file as it was. Without replace, a file that exists by then stops it, even if it appeared after the check.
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

// exportFile returns the file to write. With --plan it is always `<name>.otio` in the plan's own directory, so that
// the export never lands beside the live project: -o is refused, and the directory must still be inside the plans
// directory once links are resolved.
func (a *app) exportFile(name string) (string, error) {
	if a.plan == "" {
		return filepath.Abs(filepath.Join(a.dir(), cmp.Or(a.output, name+".otio")))
	}
	if a.output != "" {
		return "", errors.New("-o cannot be used with --plan; the export goes into the plan's directory")
	}
	root, err := filepath.EvalSymlinks(filepath.Join(a.dir(), workDir, plansDir))
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(a.dir(), a.workDir()))
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(root, dir); err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("the directory of plan %s is outside the plans directory", a.plan)
	}
	return filepath.Abs(filepath.Join(dir, name+".otio"))
}
