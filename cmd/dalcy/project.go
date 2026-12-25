package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/inspect"
	"github.com/dalcyhq/dalcy/internal/project"
)

// workDir is the directory beside the project file that holds dalcy's working files.
const workDir = ".dalcy"

// The files `render --report` writes. The report and the sheet take the output's name without its extension.
const (
	verifyReportExt = ".verify.json"
	sheetExt        = ".sheet.png"
	scriptFile      = "render.sh"
)

// reportFiles lists the files `render --report` writes, for the flag text and the guide.
var reportFiles = []struct{ name, what string }{
	{"<out>" + verifyReportExt, "the verify report"},
	{"<out>" + sheetExt, "the contact sheet of the rendered file"},
	{workDir + "/" + scriptFile, "the ffmpeg command that repeats the render"},
}

// reportFileList returns the names of reportFiles, such as "a, b and c".
func reportFileList() string {
	names := make([]string, len(reportFiles))
	for i, f := range reportFiles {
		names[i] = f.name
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

type checkClip struct {
	Track int    `json:"track"`
	ID    string `json:"id,omitempty"`
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Media string `json:"media,omitempty"`
	// Volume is set when the clip's level is constant.
	Volume float64 `json:"volume_db,omitempty"`
	// Transition and Overlap describe the blend from the previous clip.
	Transition string `json:"transition,omitempty"`
	Overlap    int    `json:"transition_frames,omitempty"`
	In         int    `json:"in_frame"`
	Out        int    `json:"out_frame"`
	Start      int    `json:"start_frame"`
	End        int    `json:"end_frame"`
	Audio      bool   `json:"audio"`
	// Speed is P/Q of a retimed clip, which then lasts End-Start frames for the In-Out source frames.
	Speed string `json:"speed,omitempty"`
}

type checkResult struct {
	Project string `json:"project"`
	FPS     int    `json:"fps"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Frames  int    `json:"frames"`
	// Revision names the project file's exact bytes; edit plan needs it as --base.
	Revision string `json:"revision"`
	// Steps are the ops, in order.
	Steps []planStep `json:"steps"`
	// Copy is set for a project with `output.copy`: where the copy starts and how many pictures it holds.
	Copy        *copyInfo            `json:"copy,omitempty"`
	Clips       []checkClip          `json:"clips"`
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

type renderResult struct {
	Output string `json:"output"`
	Graph  string `json:"graph"`
	// Script is empty for a preview and without --report.
	Script string `json:"script,omitempty"`
	// Key names a preview by what it is made from: see compile.Plan.Key. It is empty if a file changed during the render.
	Key string `json:"key,omitempty"`
	// Inputs are set for a preview: see previewInputs.
	Inputs  []string `json:"inputs,omitempty"`
	Log     string   `json:"log"`
	Frames  int      `json:"frames"`
	Seconds float64  `json:"elapsed_s"`
	// Notes say, for each video clip, where its picture input starts, or why it is decoded from the first frame.
	Notes []string `json:"notes"`
	// Checks are set for a full render. VerifyReport and Sheet are set with --report.
	VerifyReport string               `json:"verify_report,omitempty"`
	Sheet        string               `json:"sheet,omitempty"`
	Checks       []inspect.Check      `json:"checks,omitempty"`
	Diagnostics  []project.Diagnostic `json:"diagnostics"`
}

// load reads the project. When the returned timeline is nil, the failure has been reported and code is the exit
// status.
func (a *app) load(ctx context.Context) (*ffmpeg.Tools, *project.Timeline, []project.Diagnostic, int) {
	tools, err := ffmpeg.Find(ctx)
	if err != nil {
		return nil, nil, nil, a.fail(exitFFmpeg, "ffmpeg", err)
	}
	prober := ffmpeg.NewProber(tools, filepath.Join(a.dir(), a.workDir(), "probe"))
	a.prober = prober
	load := project.LoadIn
	if a.textOnly {
		load = project.LoadWithoutFonts
	}
	if a.renderOutput != "" {
		load = func(ctx context.Context, path, dir string, p project.Prober) (*project.Timeline, []project.Diagnostic, error) {
			return project.LoadInTo(ctx, path, dir, p, a.renderOutput)
		}
	}
	tl, ds, err := load(ctx, a.project, a.dir(), prober)
	if err != nil {
		return nil, nil, nil, a.fail(exitProject, "project_file", err)
	}
	if tl == nil {
		out := make([]diagnostic, len(ds))
		for i, d := range ds {
			d.File = cmp.Or(a.shownFile, d.File)
			out[i] = diagnostic{Diagnostic: d}
		}
		return nil, nil, nil, a.report(exitProject, out)
	}
	if a.planRevision != "" && tl.Revision != a.planRevision {
		return nil, nil, nil, a.fail(exitProject, "plan", fmt.Errorf("the candidate of plan %s has changed since it was planned", a.plan))
	}
	if ds == nil {
		ds = []project.Diagnostic{}
	}
	tl.FullDecode = a.fullDecode
	if !tl.FullDecode {
		a.checkSeeks(ctx, tools, prober, tl)
	}
	return tools, tl, ds, exitOK
}

// notesOf returns the plan's notes, never nil, so that JSON shows an empty list.
func notesOf(plan *compile.Plan) []string {
	if plan.Notes == nil {
		return []string{}
	}
	return plan.Notes
}

func (a *app) check(ctx context.Context) int {
	tools, tl, ds, code := a.load(ctx)
	if tl == nil {
		return code
	}
	// `--draft` makes check ask about the draft picture, which is the one a draft render encodes.
	if err := compile.HardwareRefusal(ctx, tools, tl, a.draft); err != nil {
		return a.fail(exitProject, "hardware", err)
	}
	if err := compile.EditSizeRefusal(tl, a.draft); err != nil {
		return a.fail(exitProject, "size", err)
	}
	var copied *copyInfo
	if tl.Output.Copy {
		if copied, code = a.copyCheck(ctx, tl); copied == nil {
			return code
		}
	}
	if a.json {
		res := checkResult{Copy: copied, Project: a.project, FPS: tl.FPS, Width: tl.Width, Height: tl.Height, Frames: tl.Frames(), Diagnostics: ds}
		res.Revision = tl.Revision
		all := make([]int, len(tl.Steps))
		for i := range all {
			all[i] = i
		}
		res.Steps = planSteps(tl, all)
		for i, t := range tl.Tracks {
			for _, c := range t.Clips {
				var volume float64
				if len(c.Volume) == 1 {
					volume = c.Volume[0].Value
				}
				var speed string
				if c.Retime != nil {
					speed = "ramp"
					if c.Retime.P > 0 {
						speed = fmt.Sprintf("%d/%d", c.Retime.P, c.Retime.Q)
					}
				}
				res.Clips = append(res.Clips, checkClip{Speed: speed,
					Track: i, ID: c.ID, Path: c.Path, Kind: string(c.Kind), Media: c.Media, Volume: volume,
					Transition: c.Transition, Overlap: c.Overlap,
					In: c.In, Out: c.Out, Start: c.Start, End: c.End(), Audio: c.Audio,
				})
			}
		}
		return a.emit(res)
	}
	a.warn(ds)
	fmt.Fprintf(a.stdout, "%s: ok: %s\n", a.project, tl)
	if copied != nil {
		fmt.Fprintf(a.stdout, "copy cut: starts at source frame %d, %d frames before in, and holds %d to %d frames\n",
			copied.StartFrame, copied.LeadFrames, copied.Frames, copied.MaxFrames)
	}
	return exitOK
}

func (a *app) warn(ds []project.Diagnostic) {
	for _, d := range ds {
		fmt.Fprintln(a.stderr, d.String())
	}
}

// render writes the project's output file, or a preview of it under .dalcy/ when --range or --draft is given. A
// preview leaves the full render and its graph and script alone.
func (a *app) render(ctx context.Context) int {
	if a.chunks == 0 && a.jobs != 1 {
		return a.fail(exitProject, "usage", errors.New("--jobs goes only with --chunks"))
	}
	if a.chunks != 0 && (a.chunks < 1 || a.span != "" || a.draft) || a.jobs < 1 {
		return a.fail(exitProject, "usage", errors.New("--chunks takes a count of 1 or more, with --jobs of 1 or more, "+
			"and only a full render: it cannot be used with --range or --draft"))
	}
	if a.renderOutput != "" && (a.span != "" || a.draft || !filepath.IsLocal(a.renderOutput)) {
		return a.fail(exitProject, "usage", errors.New("-o names the file of a full render, relative to the project and inside "+
			"its folder: it cannot be used with --range or --draft"))
	}
	// One spelling for the check, the project and ffmpeg: a dir/.. that the check reads lexically never reaches ffmpeg.
	if a.renderOutput != "" {
		a.renderOutput = filepath.Clean(a.renderOutput)
	}
	if a.withReport && (a.span != "" || a.draft) {
		return a.fail(exitProject, "usage", errors.New("--report only goes with a full render: it cannot be used with --range or --draft"))
	}
	tools, tl, ds, code := a.load(ctx)
	if tl == nil {
		return code
	}
	if a.renderOutput != "" {
		if err := checkInside(tl.Dir, resolve(tl.Dir, a.renderOutput)); err != nil {
			return a.fail(exitProject, "usage", fmt.Errorf("-o: %w", err))
		}
	}
	if tl.Output.Copy {
		return a.copyRender(ctx, tools, tl, ds)
	}
	var windows []compile.Window
	if a.chunks > 0 {
		var err error
		if err := checkChunkCodec(tl); err != nil {
			return a.fail(exitProject, "chunks", err)
		}
		if windows, err = compile.Splits(tl, a.chunks); err != nil {
			return a.fail(exitProject, "chunks", err)
		}
		if err := checkPartLength(tl, windows); err != nil {
			return a.fail(exitProject, "chunks", err)
		}
		abs, err := filepath.Abs(tl.Dir)
		if err != nil {
			return a.fail(exitProject, "chunks", err)
		}
		release, err := chunkLock(resolve(abs, filepath.Join(a.workDir(), "chunks.lock")))
		if err != nil {
			return a.fail(exitProject, "chunks", err)
		}
		defer release()
	}

	if err := compile.HardwareRefusal(ctx, tools, tl, a.draft); err != nil {
		return a.fail(exitProject, "hardware", err)
	}
	if err := compile.EditSizeRefusal(tl, a.draft); err != nil {
		return a.fail(exitProject, "size", err)
	}
	if code := a.stabilize(ctx, tools, tl); code != exitOK {
		return code
	}
	var opts compile.Options
	// ffmpeg runs in the project directory, so these names are relative to it.
	graphName := filepath.Join(a.workDir(), "graph.txt")
	logName := filepath.Join(a.workDir(), "ffmpeg.log")
	scriptName := filepath.Join(a.workDir(), scriptFile)
	full := true
	// A plan's full render goes beside its candidate, not over the project's own output.
	opts.Output = a.fullOutput(tl)
	if a.span != "" || a.draft {
		if a.span != "" {
			w, warnings, err := window(tl, a.span)
			if err != nil {
				return a.fail(exitProject, project.CodeRange, err)
			}
			ds = append(ds, warnings...)
			opts.Window = w
		}
		var name string
		name, graphName, opts = a.previewOptions(tl, opts.Window, a.draft)
		logName = filepath.Join(a.previewDir(), name+".log")
		scriptName, full = "", false
	}
	if !a.json {
		a.warn(ds)
	}

	if full {
		var code int
		if opts.Loudness, code = a.measureLoudness(ctx, tools, tl); code != exitOK {
			return code
		}
	}
	plan, err := compile.Build(tl, graphName, opts)
	if err != nil {
		return a.fail(exitProject, "compile", err)
	}
	// The caller may run from another directory, so the paths reported are absolute.
	dir, err := filepath.Abs(tl.Dir)
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	res := renderResult{
		Output:      resolve(dir, plan.Output),
		Graph:       filepath.Join(dir, graphName),
		Log:         filepath.Join(dir, logName),
		Frames:      plan.Frames,
		Notes:       notesOf(plan),
		Diagnostics: ds,
	}
	if !full {
		if res.Key, err = previewKey(tools, tl, plan); err != nil {
			return a.fail(exitProject, "key", err)
		}
		if res.Inputs, err = a.previewInputs(tl, plan); err != nil {
			return a.fail(exitProject, "inputs", err)
		}
	}
	if full && a.withReport {
		res.Script = filepath.Join(dir, scriptName)
	}
	if err := writePlan(plan, res.Graph, res.Output); err != nil {
		return a.fail(exitProject, "write", err)
	}
	if res.Script != "" {
		if err := os.WriteFile(res.Script, []byte(plan.Script(tools.FFmpeg, a.depth())), 0o755); err != nil {
			return a.fail(exitProject, "write", fmt.Errorf("failed to write the render script: %w", err))
		}
	}

	var reporter ffmpeg.ProgressReporter
	if !a.json {
		reporter = &percent{w: a.stderr, total: plan.Frames, last: -1}
	}
	start := time.Now()
	if windows != nil {
		// The script repeats the render in one pass, which gives the same picture and sound.
		err = a.chunkedRender(ctx, tools, tl, windows, opts.Loudness, plan.Output, res.Log)
	} else {
		err = tools.Run(ctx, tl.Dir, plan.Args, res.Log, reporter)
	}
	if err != nil {
		return a.ffmpegFailed(err)
	}
	res.Seconds = time.Since(start).Seconds()
	if !full {
		if after, err := previewKey(tools, tl, plan); err != nil || after != res.Key {
			res.Key = ""
		}
	}
	// A preview is not verified.
	var failed []inspect.Check
	if full {
		report, code := a.inspectRender(ctx, tools, tl, &res)
		if report == nil {
			return code
		}
		res.Checks = report.Checks
		if !report.Pass {
			failed = report.Checks
		}
	}
	if failed != nil {
		return a.verifyFailed(res.Output, failed)
	}
	if a.json {
		return a.emit(res)
	}
	fmt.Fprintf(a.stdout, "%s: %d frames in %.1fs\n%s\n", res.Output, res.Frames, res.Seconds, res.Graph)
	if res.Script != "" {
		fmt.Fprintf(a.stdout, "%s\n%s\n%s\n", res.Script, res.VerifyReport, res.Sheet)
	}
	if full {
		a.printChecks(res.Checks)
	}
	return exitOK
}

// previewOptions returns the name, the graph file and the options of a preview of window w, or of the whole timeline when
// w is zero.
func (a *app) previewOptions(tl *project.Timeline, w compile.Window, draft bool) (string, string, compile.Options) {
	name, ext := "draft", ".mp4"
	if w != (compile.Window{}) {
		name = fmt.Sprintf("range-%d-%d", w.From, w.To)
		if draft {
			name = "draft-" + name
		}
	}
	if !draft {
		ext = filepath.Ext(tl.Output.File)
	}
	return name, filepath.Join(a.previewDir(), name+".graph.txt"),
		compile.Options{Window: w, Draft: draft, Output: filepath.Join(a.previewDir(), name+ext)}
}

// writePlan creates the directories of a run and writes its filter graph.
func writePlan(plan *compile.Plan, graph, output string) error {
	for _, dir := range []string{filepath.Dir(graph), filepath.Dir(output)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("failed to create %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(graph, []byte(plan.Graph), 0o644); err != nil {
		return fmt.Errorf("failed to write the filter graph: %w", err)
	}
	return nil
}

func resolve(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}
