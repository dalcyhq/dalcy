package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/inspect"
	"github.com/dalcyhq/dalcy/internal/project"
)

type soundResult struct {
	// Source is "the timeline mix" or the file that was drawn.
	Source   string  `json:"source"`
	From     float64 `json:"from_s"`
	To       float64 `json:"to_s"`
	TopHz    int     `json:"top_hz"`
	Waveform string  `json:"waveform"`
	Spectrum string  `json:"spectrum"`
	// Scale says what the levels are: dBFS, decibels under digital full scale.
	Scale    string                 `json:"scale"`
	Measured bool                   `json:"measured"`
	Channels []inspect.ChannelLevel `json:"channels"`
	Summary  string                 `json:"summary"`
	// Diagnostics are the project's own warnings.
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

// sound draws the waveform and the spectrum of a span of the timeline's mix, or of the first audio stream of one
// file, and reports the level of each channel.
func (a *app) sound(ctx context.Context, files []string) int {
	if a.span == "" {
		return a.fail(exitProject, "usage", errors.New("sound needs --range, such as --range 10s-15s"))
	}
	if len(files) > 0 && a.plan != "" {
		return a.fail(exitProject, "usage", errors.New("sound of a file reads no project, so it takes no --plan"))
	}
	from, to, err := project.ParseSpan(a.span)
	if err != nil {
		return a.fail(exitProject, project.CodeTime, err)
	}
	var (
		tools  *ffmpeg.Tools
		tl     *project.Timeline
		ds     = []project.Diagnostic{}
		dir    = a.dir()
		fps    int
		rate   int
		length int64
		args   []string
		graph  string
		pad    = "[0:a:0]"
		source = "the timeline mix before output loudness and limiter"
		stem   = "sound"
	)
	if len(files) == 0 {
		var code int
		if tools, tl, ds, code = a.load(ctx); tl == nil {
			return code
		}
		dir, fps, rate = tl.Dir, tl.FPS, tl.AudioRate
		length = compile.SampleAt(tl.SoundFrames(), tl.FPS, rate)
		if !slices.ContainsFunc(tl.Clips(), func(c *project.PlacedClip) bool { return c.Audio }) {
			return a.fail(exitProject, project.CodeMediaFile, errors.New("the timeline has no sound to draw"))
		}
		args, graph = compile.Sound(tl, "mix")
		pad = "[mix]"
	} else {
		if tools, err = ffmpeg.Find(ctx); err != nil {
			return a.fail(exitFFmpeg, "ffmpeg", err)
		}
		abs, err := filepath.Abs(files[0])
		if err != nil {
			return a.fail(exitProject, project.CodeMediaFile, err)
		}
		info, err := ffmpeg.NewProber(tools, "").Probe(ctx, abs)
		if err != nil {
			return a.fail(exitProject, project.CodeMediaFile, err)
		}
		if info.Audio == nil {
			return a.fail(exitProject, project.CodeMediaFile, fmt.Errorf("%s has no sound", files[0]))
		}
		rate, source, stem = info.Audio.SampleRate, filepath.Base(files[0]), "sound-"+filepath.Base(files[0])
		length = inspect.SoundSamples(info.Audio.Duration, rate)
		args = []string{"-hide_banner", "-nostdin", "-y", "-i", compile.FileArg(abs)}
	}
	start, ok1 := from.Seconds(fps)
	end, ok2 := to.Seconds(fps)
	if !ok1 || !ok2 {
		return a.fail(exitProject, project.CodeTime, errors.New("a time in frames needs a project; write the range in seconds, such as 10s-15s"))
	}
	r := inspect.SoundRequest{From: start, To: end, Top: a.top, Rate: rate}
	if err := r.Check(length); err != nil {
		return a.fail(exitProject, project.CodeRange, err)
	}

	name := fmt.Sprintf("%s-%g-%g", stem, r.From, r.To)
	wave := filepath.Join(a.previewDir(), name+"-wave.png")
	spectrum := filepath.Join(a.previewDir(), fmt.Sprintf("%s-top%d-spectrum.png", name, r.Top))
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	for _, f := range []string{wave, spectrum} {
		if _, err := os.Stat(filepath.Join(absDir, f)); err == nil && !a.force {
			return a.fail(exitProject, "exists", fmt.Errorf("%s exists; use --force to replace it", filepath.Join(absDir, f)))
		}
	}
	graphName := filepath.Join(a.previewDir(), name+".graph.txt")
	plan := inspect.Sound(args, graph, pad[1:len(pad)-1], r, graphName, filepath.Join(absDir, wave), filepath.Join(absDir, spectrum))
	if err := writePlan(plan, filepath.Join(absDir, graphName), filepath.Join(absDir, wave)); err != nil {
		return a.fail(exitProject, "write", err)
	}
	logPath := filepath.Join(absDir, a.previewDir(), name+".log")
	if err := tools.Run(ctx, absDir, plan.Args, logPath, nil); err != nil {
		return a.ffmpegFailed(err)
	}
	log, err := os.ReadFile(logPath)
	if err != nil {
		return a.fail(exitProject, "read", err)
	}
	levels := inspect.ParseSound(string(log))
	// A run that wrote no picture or printed no levels measured nothing, and silence is not what it found.
	for _, f := range []string{wave, spectrum} {
		if st, err := os.Stat(filepath.Join(absDir, f)); err != nil || st.Size() == 0 {
			return a.fail(exitFFmpeg, "ffmpeg", fmt.Errorf("ffmpeg wrote no picture %s (log: %s)", f, logPath))
		}
	}
	if len(levels) == 0 {
		return a.fail(exitFFmpeg, "ffmpeg", fmt.Errorf("ffmpeg printed no levels (log: %s)", logPath))
	}
	summary, measured := inspect.SoundSummary(source, r, levels)
	res := soundResult{Source: source, From: r.From, To: r.To, TopHz: r.Top, Waveform: filepath.Join(absDir, wave),
		Spectrum: filepath.Join(absDir, spectrum), Scale: "dBFS", Measured: measured, Channels: levels, Summary: summary,
		Diagnostics: ds}
	if a.json {
		return a.emit(res)
	}
	a.warn(ds)
	fmt.Fprintln(a.stdout, res.Waveform)
	fmt.Fprintln(a.stdout, res.Spectrum)
	fmt.Fprintln(a.stdout, summary)
	return exitOK
}
