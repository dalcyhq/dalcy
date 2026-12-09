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
	if err := checkReplaceable(file, a.force); err != nil {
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

// checkReplaceable refuses an output file that already exists, unless force is set and the file is an OTIO file that
// dalcy wrote: a JSON document whose top-level object is a Timeline with metadata.dalcy.exporter set to otio.Exporter.
// Any other file stays as it is, whatever it is.
func checkReplaceable(file string, force bool) error {
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if !force {
		return fmt.Errorf("%s exists; --force replaces a file that an earlier export wrote", file)
	}
	var head struct {
		Schema   string `json:"OTIO_SCHEMA"`
		Metadata struct {
			Dalcy struct {
				Exporter string `json:"exporter"`
			} `json:"dalcy"`
		} `json:"metadata"`
	}
	if err := json.NewDecoder(f).Decode(&head); err != nil || head.Schema != otio.SchemaTimeline || head.Metadata.Dalcy.Exporter != otio.Exporter {
		return fmt.Errorf("%s is not an OTIO file written by dalcy export, so it is left as it is", file)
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
