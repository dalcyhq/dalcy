package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/inspect"
	"github.com/dalcyhq/dalcy/internal/project"
)

// frameAt converts a time given on the command line to a timeline frame, with a warning when it falls between
// frames.
func frameAt(tl *project.Timeline, t project.Time) (int, []project.Diagnostic) {
	n, onGrid := t.Frame(tl.FPS)
	if onGrid {
		return int(n), nil
	}
	return int(n), []project.Diagnostic{{
		Severity: project.SeverityWarning, Code: project.CodeOffGrid, File: tl.File,
		Message: fmt.Sprintf("%s falls between frames at %d fps; using frame %d", t, tl.FPS, n),
	}}
}

// window resolves --range against the whole timeline.
func window(tl *project.Timeline, span string) (compile.Window, []project.Diagnostic, error) {
	from, to, err := project.ParseSpan(span)
	if err != nil {
		return compile.Window{}, nil, err
	}
	a, warnings := frameAt(tl, from)
	b, more := frameAt(tl, to)
	if a >= b || b > tl.Frames() {
		return compile.Window{}, nil, fmt.Errorf("range %s is frames %d-%d; it must be non-empty and end by frame %d", span, a, b, tl.Frames())
	}
	return compile.Window{From: a, To: b}, append(warnings, more...), nil
}

type graphResult struct {
	// Command is the ffmpeg program followed by its arguments.
	Command []string `json:"command"`
	Graph   string   `json:"graph"`
	// Notes say, for each video clip, where its picture input starts, or why it is decoded from the first frame.
	Notes       []string             `json:"notes"`
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

type draftKey struct {
	From int `json:"from"`
	To   int `json:"to"`
	// Key is the one `render --draft --range` reports for these frames.
	Key string `json:"key,omitempty"`
}

type draftKeysResult struct {
	Drafts      []draftKey           `json:"drafts"`
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

// draftKeys prints the key of the draft render of each range of --draft-ranges, without rendering it. A caller that kept
// a draft finds out here whether it is still what a render would write.
func (a *app) draftKeys(tools *ffmpeg.Tools, tl *project.Timeline, ds []project.Diagnostic) int {
	if tl.Output.Copy {
		why := compile.CopyRefusal{Code: compile.CopyRender, Detail: "--draft-ranges was given"}
		return a.fail(exitProject, string(why.Code), &why)
	}
	res := draftKeysResult{Drafts: []draftKey{}, Diagnostics: ds}
	for span := range strings.SplitSeq(a.draftRanges, ",") {
		w, warnings, err := window(tl, span)
		if err != nil {
			return a.fail(exitProject, project.CodeRange, err)
		}
		_, graphName, opts := a.previewOptions(tl, w, true)
		plan, err := compile.Build(tl, graphName, opts)
		if err != nil {
			return a.fail(exitProject, "compile", err)
		}
		key, err := previewKey(tools, tl, plan)
		if err != nil {
			return a.fail(exitProject, "key", err)
		}
		res.Drafts = append(res.Drafts, draftKey{From: w.From, To: w.To, Key: key})
		res.Diagnostics = append(res.Diagnostics, warnings...)
	}
	if a.json {
		return a.emit(res)
	}
	a.warn(res.Diagnostics)
	for _, d := range res.Drafts {
		fmt.Fprintf(a.stdout, "%df-%df %s\n", d.From, d.To, d.Key)
	}
	return exitOK
}

// graph prints the command and filter graph of a full render without running it, or the keys of draft renders.
func (a *app) graph(ctx context.Context) int {
	tools, tl, ds, code := a.load(ctx)
	if tl == nil {
		return code
	}
	if code := a.stabilize(ctx, tools, tl); code != exitOK {
		return code
	}
	if a.draftRanges != "" {
		if err := compile.HardwareRefusal(ctx, tools, tl, true); err != nil {
			return a.fail(exitProject, "hardware", err)
		}
		return a.draftKeys(tools, tl, ds)
	}
	graphName := filepath.Join(a.workDir(), "graph.txt")
	loudness, code := a.measureLoudness(ctx, tools, tl)
	if code != exitOK {
		return code
	}
	plan, err := compile.Build(tl, graphName, compile.Options{Output: a.fullOutput(tl), Loudness: loudness})
	if err != nil {
		return a.fail(exitProject, "compile", err)
	}
	if a.json {
		return a.emit(graphResult{Command: append([]string{tools.FFmpeg}, plan.Args...), Graph: plan.Graph, Notes: notesOf(plan), Diagnostics: ds})
	}
	a.warn(ds)
	fmt.Fprintf(a.stdout, "%s\n# render writes this graph to %s\n", plan.Script(tools.FFmpeg, a.depth()), graphName)
	for _, n := range plan.Notes {
		fmt.Fprintf(a.stdout, "# %s\n", n)
	}
	fmt.Fprint(a.stdout, plan.Graph)
	return exitOK
}

type stillResult struct {
	Output string `json:"output"`
	Frame  int    `json:"frame"`
	// Inputs: see previewInputs.
	Inputs      []string             `json:"inputs"`
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

func (a *app) still(ctx context.Context) int {
	tools, tl, frame, ds, code := a.frameFor(ctx, "still")
	if tl == nil {
		return code
	}
	name := fmt.Sprintf("still-%d", frame)
	graphName := filepath.Join(a.previewDir(), name+".graph.txt")
	plan, err := inspect.Still(tl, frame, graphName, filepath.Join(a.previewDir(), name+".png"))
	if err != nil {
		return a.fail(exitProject, "compile", err)
	}
	inputs, err := a.previewInputs(tl, plan)
	if err != nil {
		return a.fail(exitProject, "inputs", err)
	}
	output, code := a.runPreview(ctx, tools, tl.Dir, name, graphName, plan)
	if code != exitOK {
		return code
	}
	if a.json {
		return a.emit(stillResult{Output: output, Frame: frame, Inputs: inputs, Diagnostics: ds})
	}
	a.warn(ds)
	fmt.Fprintln(a.stdout, output)
	return exitOK
}

type scopeResult struct {
	Waveform    string               `json:"waveform"`
	Vectorscope string               `json:"vectorscope"`
	Frame       int                  `json:"frame"`
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

func (a *app) scope(ctx context.Context) int {
	tools, tl, frame, ds, code := a.frameFor(ctx, "scope")
	if tl == nil {
		return code
	}
	name := fmt.Sprintf("scope-%d", frame)
	graphName := filepath.Join(a.previewDir(), name+".graph.txt")
	vector := filepath.Join(a.previewDir(), name+"-vectorscope.png")
	plan, err := inspect.Scope(tl, frame, graphName, filepath.Join(a.previewDir(), name+"-waveform.png"), vector)
	if err != nil {
		return a.fail(exitProject, "compile", err)
	}
	waveform, code := a.runPreview(ctx, tools, tl.Dir, name, graphName, plan)
	if code != exitOK {
		return code
	}
	vector = filepath.Join(filepath.Dir(waveform), filepath.Base(vector))
	if a.json {
		return a.emit(scopeResult{Waveform: waveform, Vectorscope: vector, Frame: frame, Diagnostics: ds})
	}
	a.warn(ds)
	fmt.Fprintln(a.stdout, waveform)
	fmt.Fprintln(a.stdout, vector)
	return exitOK
}

// frameFor loads the project and finds the frame named by --at. The timeline is nil when it cannot, and the code is
// then the exit code.
func (a *app) frameFor(ctx context.Context, command string) (*ffmpeg.Tools, *project.Timeline, int, []project.Diagnostic, int) {
	if a.at == "" {
		return nil, nil, 0, nil, a.fail(exitProject, "usage", fmt.Errorf("%s needs --at, such as --at 12.5s", command))
	}
	at, err := project.ParseTime(a.at)
	if err != nil {
		return nil, nil, 0, nil, a.fail(exitProject, project.CodeTime, err)
	}
	tools, tl, ds, code := a.load(ctx)
	if tl == nil {
		return nil, nil, 0, nil, code
	}
	if code := a.stabilize(ctx, tools, tl); code != exitOK {
		return nil, nil, 0, nil, code
	}
	frame, warnings := frameAt(tl, at)
	if frame >= tl.Frames() {
		return nil, nil, 0, nil, a.fail(exitProject, project.CodeRange,
			fmt.Errorf("%s is frame %d; the timeline ends before frame %d", a.at, frame, tl.Frames()))
	}
	return tools, tl, frame, append(ds, warnings...), exitOK
}

// runPreview writes the graph of plan and runs it in dir. It returns the absolute path of the output.
func (a *app) runPreview(ctx context.Context, tools *ffmpeg.Tools, dir, name, graphName string, plan *compile.Plan) (string, int) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", a.fail(exitProject, "write", err)
	}
	output := resolve(abs, plan.Output)
	if err := writePlan(plan, filepath.Join(abs, graphName), output); err != nil {
		return "", a.fail(exitProject, "write", err)
	}
	if err := tools.Run(ctx, abs, plan.Args, filepath.Join(abs, a.previewDir(), name+".log"), nil); err != nil {
		return "", a.ffmpegFailed(err)
	}
	return output, exitOK
}

type sheetResult struct {
	Output      string               `json:"output"`
	Tiles       []inspect.Tile       `json:"tiles"`
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

// sheet draws a grid of stills of the timeline, or of one media file when a file is named. A sheet of a file needs
// no project; its working files go beside the place the project would be.
func (a *app) sheet(ctx context.Context, files []string) int {
	var (
		tools *ffmpeg.Tools
		tl    *project.Timeline
		ds    = []project.Diagnostic{}
		dir   string
		name  = "sheet"
	)
	if len(files) == 0 {
		var code int
		tools, tl, ds, code = a.load(ctx)
		if tl == nil {
			return code
		}
		if code = a.stabilize(ctx, tools, tl); code != exitOK {
			return code
		}
		dir = tl.Dir
	} else {
		var err error
		if tools, err = ffmpeg.Find(ctx); err != nil {
			return a.fail(exitFFmpeg, "ffmpeg", err)
		}
		dir = a.dir()
		name = "sheet-" + filepath.Base(files[0])
	}

	sf := a.sheetFiles(filepath.Join(a.previewDir(), name+".png"))
	var sheet *inspect.Sheet
	var err error
	if tl != nil {
		sheet, err = inspect.TimelineSheet(tl, sf)
	} else {
		sheet, err = fileSheet(ctx, tools, files[0], sf)
	}
	if errors.Is(err, inspect.ErrUnknownLength) {
		return a.fail(exitProject, project.CodeUnknownLength, err)
	}
	if err != nil && tl == nil {
		return a.fail(exitProject, project.CodeMediaFile, err)
	}
	if err != nil {
		return a.fail(exitProject, "sheet", err)
	}
	output, code := a.runSheet(ctx, tools, dir, sf, sheet)
	if code != exitOK {
		return code
	}
	if a.json {
		return a.emit(sheetResult{Output: output, Tiles: sheet.Tiles, Diagnostics: ds})
	}
	a.warn(ds)
	fmt.Fprintln(a.stdout, output)
	return exitOK
}

// sheetFiles names the working files of a sheet written to output. Labels are numbered, not named after their
// clips, because their paths are written into the filter graph.
func (a *app) sheetFiles(output string) inspect.SheetFiles {
	return inspect.SheetFiles{
		Graph:  filepath.Join(a.previewDir(), "sheet.graph.txt"),
		Output: output,
		LabelFile: func(i int) string {
			return filepath.ToSlash(filepath.Join(a.previewDir(), fmt.Sprintf("label-%d.txt", i)))
		},
	}
}

// runSheet writes the labels of a planned sheet and runs it in dir. It returns the absolute path of the sheet.
func (a *app) runSheet(ctx context.Context, tools *ffmpeg.Tools, dir string, sf inspect.SheetFiles, sheet *inspect.Sheet) (string, int) {
	if err := os.MkdirAll(filepath.Join(dir, a.previewDir()), 0o755); err != nil {
		return "", a.fail(exitProject, "write", err)
	}
	for i, tile := range sheet.Tiles {
		if err := os.WriteFile(filepath.Join(dir, sf.LabelFile(i)), []byte(tile.Label()), 0o644); err != nil {
			return "", a.fail(exitProject, "write", err)
		}
	}
	return a.runPreview(ctx, tools, dir, "sheet", sf.Graph, sheet.Plan)
}

// fileSheet plans a sheet of a file named relative to the current directory.
func fileSheet(ctx context.Context, tools *ffmpeg.Tools, file string, sf inspect.SheetFiles) (*inspect.Sheet, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	info, err := ffmpeg.NewProber(tools, "").Probe(ctx, abs)
	if err != nil {
		return nil, err
	}
	return inspect.FileSheet(abs, info, sf)
}
