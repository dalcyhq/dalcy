package main

import (
	"context"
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

// copyInfo is what `dalcy check --json` says about the copy cut of a project with `output.copy`.
type copyInfo struct {
	// StartFrame is the keyframe where the copy begins and LeadFrames how many pictures before `in` that is. Both count
	// the source's pictures.
	StartFrame int `json:"start_frame"`
	LeadFrames int `json:"lead_frames"`
	// Frames and MaxFrames are the fewest and most pictures the copy holds.
	Frames    int `json:"frames"`
	MaxFrames int `json:"max_frames"`
}

func copyInfoOf(p *compile.CopyPlan) *copyInfo {
	return &copyInfo{StartFrame: p.Start, LeadFrames: p.Lead(), Frames: p.Frames(), MaxFrames: p.Frames() + p.Delay}
}

// copyFlags refuses the render options that a copy cut cannot honour.
func (a *app) copyFlags() *compile.CopyRefusal {
	var used []string
	for _, f := range []struct {
		name string
		set  bool
	}{{"--range", a.span != ""}, {"--draft", a.draft}, {"--chunks", a.chunks != 0}, {"--report", a.withReport}} {
		if f.set {
			used = append(used, f.name)
		}
	}
	if len(used) == 0 {
		return nil
	}
	return &compile.CopyRefusal{Code: compile.CopyRender, Detail: strings.Join(used, ", ") + " was given"}
}

// copyRender writes the project's output by copying the clip's streams. It never encodes: a project that CopyCut
// refuses fails here.
func (a *app) copyRender(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, ds []project.Diagnostic) int {
	if why := a.copyFlags(); why != nil {
		return a.fail(exitProject, string(why.Code), why)
	}
	plan, why, err := compile.CopyCut(ctx, tl, a.prober)
	if err != nil {
		return a.fail(exitFFmpeg, "ffmpeg", err)
	}
	if why != nil {
		return a.fail(exitProject, string(why.Code), why)
	}
	if out := a.fullOutput(tl); out != "" {
		plan.Output = compile.FileArg(out)
		plan.Args[len(plan.Args)-1] = plan.Output
	}
	dir, err := filepath.Abs(tl.Dir)
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	graphName, logName := filepath.Join(a.workDir(), "graph.txt"), filepath.Join(a.workDir(), "ffmpeg.log")
	res := renderResult{
		Output: resolve(dir, plan.Output), Graph: filepath.Join(dir, graphName), Log: filepath.Join(dir, logName),
		Frames: plan.Frames(), Diagnostics: ds,
		Notes: []string{fmt.Sprintf("%s: copied from frame %d, the keyframe %d pictures before in, to frame %d, with up to %d more pictures after it",
			plan.File, plan.Start, plan.Lead(), plan.Out, plan.Delay)},
	}
	for _, d := range []string{filepath.Dir(res.Graph), filepath.Dir(res.Output)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return a.fail(exitProject, "write", err)
		}
	}
	if err := os.WriteFile(res.Graph, []byte(strings.Join(plan.Args, " ")+"\n"), 0o644); err != nil {
		return a.fail(exitProject, "write", fmt.Errorf("failed to write the ffmpeg arguments: %w", err))
	}
	if !a.json {
		a.warn(ds)
	}
	var reporter ffmpeg.ProgressReporter
	if !a.json {
		reporter = &percent{w: a.stderr, total: plan.Frames() + plan.Delay, last: -1}
	}
	start := time.Now()
	if err := tools.Run(ctx, tl.Dir, plan.Args, res.Log, reporter); err != nil {
		return a.ffmpegFailed(err)
	}
	res.Seconds = time.Since(start).Seconds()
	report, code := a.inspectRender(ctx, tools, tl, &res)
	if report == nil {
		return code
	}
	res.Checks = report.Checks
	if !report.Pass {
		return a.verifyFailed(res.Output, report.Checks)
	}
	if a.json {
		return a.emit(res)
	}
	fmt.Fprintf(a.stdout, "%s: %d frames copied in %.1fs\n%s\n", res.Output, res.Frames, res.Seconds, res.Graph)
	a.printChecks(res.Checks)
	return exitOK
}

// copyCheck runs CopyCut for `dalcy check`. A refusal is reported as the command's failure.
func (a *app) copyCheck(ctx context.Context, tl *project.Timeline) (*copyInfo, int) {
	plan, why, err := compile.CopyCut(ctx, tl, a.prober)
	switch {
	case err != nil:
		return nil, a.fail(exitFFmpeg, "ffmpeg", err)
	case why != nil:
		return nil, a.fail(exitProject, string(why.Code), why)
	}
	return copyInfoOf(plan), exitOK
}

// copyText describes `output.copy` from CopyRefusals and the constants the cut and its check use.
func copyText() (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "## Copy cut\n\n`output: {copy: true}` makes `dalcy render` copy the one clip's picture and sound into the "+
		"output file without decoding or encoding them, so it is fast and loses no quality. `output.size`, `fps` and `audio_rate` "+
		"are still required and must be the source's. A copy can start only on a keyframe, so it starts at the last keyframe at or "+
		"before the clip's `in`, which can be several seconds early, and the picture and sound both start there. It ends at the "+
		"clip's `out`, and keeps up to the source's picture delay (`has_b_frames`, 0 for a source without B-frames) "+
		"more pictures after it, because ffmpeg cuts packets in decoding order, and these are the pictures decoded by then, which are not always the next ones. `dalcy check` "+
		"prints the start frame, the lead (frames before `in`) and the most frames the copy will hold, and `render` runs the "+
		"`%s` check, which reads the same plan. The copy keeps the source's codecs; a player that ignores MP4 edit lists "+
		"or starts at the first packet shows the lead frames. The scan that finds the keyframe reads at most %d packets "+
		"from %g s before `in` to %g s after it, so a source whose keyframes are further apart than that is refused. "+
		"A copy takes no `--range`, `--draft`, `--chunks` or `--report`, and `still`, `sheet` and the other commands show "+
		"the clip as an ordinary timeline from `in` to `out`.\n\n"+
		"A project that cannot be copied is refused with the code and the reason, never rendered with an encode:\n\n",
		inspect.CheckCopyCut, ffmpeg.MaxScanPackets, ffmpeg.ScanMargin, ffmpeg.ScanMargin)
	for _, r := range compile.CopyRefusals {
		fmt.Fprintf(&b, "- `%s` is refused when %s. To fix it, %s.\n", r.Code, r.Reason, r.Fix)
	}
	b.WriteString("\n" + compile.CopyMeasured() + "\n")
	return b.String(), nil
}
