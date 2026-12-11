package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/inspect"
	"github.com/dalcyhq/dalcy/internal/project"
)

const (
	tightenSilenceMin = 0.75
	tightenSilencePad = 0.12
)

func (a *app) tighten(ctx context.Context) int {
	if a.clipID == "" {
		return a.fail(exitProject, "usage", errors.New("tighten needs --clip ID"))
	}
	if !(a.minSilence > 0 && a.minSilence < math.Inf(1)) || !(a.noise <= 0 && a.noise >= -120) {
		return a.fail(exitProject, "usage", errors.New("tighten needs a finite positive --min and --noise between -120 and 0 dB"))
	}
	if err := project.CheckLanguage(a.language); err != nil {
		return a.fail(exitProject, "usage", err)
	}
	tools, tl, ds, code := a.load(ctx)
	if tl == nil {
		return code
	}
	if tl.Output.Copy {
		return a.fail(exitProject, "usage", errors.New("tighten needs a project that renders with encoding; turn off output.copy"))
	}
	clips := tl.Clips()
	idx := slices.IndexFunc(clips, func(c *project.PlacedClip) bool { return c.ID == a.clipID })
	if idx < 0 {
		return a.fail(exitProject, "usage", fmt.Errorf("no clip has id %q", a.clipID))
	}
	clip := clips[idx]
	if clip.Kind != project.ClipMedia || !clip.Audio {
		return a.fail(exitProject, "usage", fmt.Errorf("clip %q plays no source audio", a.clipID))
	}
	var model string
	if inspect.HasFillerWords(a.language) {
		model, code = a.whisperModel("tighten", a.language)
		if model == "" {
			return code
		}
	}
	file, err := filepath.Abs(resolve(tl.Dir, clip.File))
	if err != nil {
		return a.fail(exitProject, project.CodeMediaFile, err)
	}
	work, err := filepath.Abs(filepath.Join(tl.Dir, a.workDir()))
	if err == nil {
		err = os.MkdirAll(work, 0o755)
	}
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	begin := clip.Info.Audio.StartTime - clip.Info.StartTime
	end := begin + clip.Info.Audio.Duration
	fps := float64(tl.FPS)
	played := inspect.Span{From: clip.SoundOffset + float64(clip.In)/fps, To: clip.SoundOffset + float64(clip.Out)/fps}
	probeMin := max(a.minSilence, 2*tightenSilencePad)
	if rt := clip.Retime; rt != nil {
		speed := project.MinSpeed
		if rt.P > 0 {
			speed = float64(rt.P) / float64(rt.Q)
		}
		probeMin *= speed
	}
	if model != "" {
		probeMin = min(probeMin, inspect.FillerGap)
	}
	quiet, err := inspect.Silences(ctx, tools, file, work, a.noise, probeMin, end)
	if err != nil {
		return a.ffmpegFailed(err)
	}
	var fillers []inspect.Span
	if model != "" {
		fillers, err = inspect.Fillers(ctx, tools, file, model, a.language, work, compile.EncoderThreads, played, quiet)
		if err != nil {
			return a.transcribeFailed(err)
		}
	}
	ops := tightenOps(tl, clip, quiet, fillers, a.minSilence)
	if len(ops) == 0 {
		if a.json {
			return a.emit(planResult{Base: tl.Revision, Frames: tl.Frames(), Steps: []planStep{}, Diagnostics: ds})
		}
		a.warn(ds)
		fmt.Fprintln(a.stdout, "No cuts found.")
		return exitOK
	}
	src, err := os.ReadFile(a.project)
	if err != nil {
		return a.fail(exitProject, "project_file", err)
	}
	if rev := project.Revision(src); rev != tl.Revision {
		return a.fail(exitProject, "stale_base", fmt.Errorf("the project changed to revision %s while finding cuts", rev))
	}
	return a.publishPlan(ctx, src, ops, nil)
}

func tightenOps(tl *project.Timeline, clip *project.PlacedClip, quiet, fillers []inspect.Span,
	minSilence float64) []project.Op {
	type interval struct{ from, to int }
	cuts := make([]interval, 0, len(quiet)+len(fillers))
	fps := float64(tl.FPS)
	addCut := func(from, to float64) {
		// Round inward so a frame straddling a cut stays in the program.
		start, end := int(math.Ceil(from*fps-1e-9)), int(math.Floor(to*fps+1e-9))
		if start < end {
			cuts = append(cuts, interval{start, end})
		}
	}
	for _, s := range quiet {
		from, to, _, ok := tl.ProgramSpan(clip, s.From, s.To)
		if ok && to-from+1e-9 >= minSilence {
			addCut(from+tightenSilencePad, to-tightenSilencePad)
		}
	}
	for _, s := range fillers {
		if from, to, _, ok := tl.ProgramSpan(clip, s.From, s.To); ok {
			addCut(from, to)
		}
	}
	slices.SortFunc(cuts, func(a, b interval) int { return cmp.Compare(a.from, b.from) })
	merged := cuts[:0]
	for _, cut := range cuts {
		if n := len(merged) - 1; n >= 0 && cut.from <= merged[n].to {
			merged[n].to = max(merged[n].to, cut.to)
			continue
		}
		merged = append(merged, cut)
	}
	ops := make([]project.Op, 0, len(merged))
	for i := len(merged) - 1; i >= 0; i-- {
		cut := merged[i]
		ops = append(ops, project.Op{Op: project.OpRangeCut, From: fmt.Sprintf("%df", cut.from), To: fmt.Sprintf("%df", cut.to)})
	}
	return ops
}
