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

// Defaults of the detection flags.
const (
	defaultSceneThreshold = 10.0
	defaultSilenceNoise   = -40.0
	defaultSilenceMin     = 0.5
)

// understand runs scenes, silence or transcribe on a raw file.
func (a *app) understand(ctx context.Context, command, file string) int {
	tools, err := ffmpeg.Find(ctx)
	if err != nil {
		return a.fail(exitFFmpeg, "ffmpeg", err)
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return a.fail(exitProject, project.CodeMediaFile, err)
	}
	info, err := ffmpeg.NewProber(tools, "").Probe(ctx, abs)
	if err != nil {
		return a.fail(exitProject, project.CodeMediaFile, err)
	}
	work, err := filepath.Abs(filepath.Join(a.dir(), a.workDir()))
	if err == nil {
		err = os.MkdirAll(work, 0o755)
	}
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	switch command {
	case "scenes":
		if info.Video == nil {
			return a.fail(exitProject, project.CodeMediaFile, fmt.Errorf("%s has no picture", file))
		}
		scenes, err := inspect.Scenes(ctx, tools, abs, work, a.threshold)
		if err != nil {
			return a.ffmpegFailed(err)
		}
		return a.emit(map[string]any{"file": file, "threshold": a.threshold, "scenes": scenes})
	case "silence":
		if info.Audio == nil {
			return a.fail(exitProject, project.CodeMediaFile, fmt.Errorf("%s has no sound", file))
		}
		spans, err := inspect.Silences(ctx, tools, abs, work, a.noise, a.minSilence, info.Audio.Duration)
		if err != nil {
			return a.ffmpegFailed(err)
		}
		return a.emit(map[string]any{"file": file, "noise_db": a.noise, "min_s": a.minSilence, "silence": spans})
	}
	if info.Audio == nil {
		return a.fail(exitProject, project.CodeMediaFile, fmt.Errorf("%s has no sound", file))
	}
	lang := a.language
	if lang == "" {
		lang = "en"
	}
	model, code := a.whisperModel(command, lang)
	if model == "" {
		return code
	}
	t, err := inspect.Transcribe(ctx, tools, abs, model, lang, work, compile.EncoderThreads)
	if err != nil {
		return a.transcribeFailed(err)
	}
	t.File = file
	return a.emit(t)
}

// captions writes an SRT file from the transcripts of the media the timeline plays, at program time.
func (a *app) captions(ctx context.Context) int {
	a.textOnly = true
	tools, tl, _, code := a.load(ctx)
	if tl == nil {
		return code
	}
	// The default is the file the project burns in, so that render finds what this wrote.
	out := a.output
	if out == "" && tl.Captions != nil {
		out = tl.Captions.File
	}
	if out == "" {
		out = "captions.srt"
	}
	dest := resolve(tl.Dir, out)
	// Checked before transcribing, so a refused destination costs no transcription.
	if err := checkSRTDestination(tl, dest, ""); err != nil {
		return a.fail(exitProject, "usage", err)
	}
	lang := a.language
	if lang == "" && tl.Captions != nil {
		lang = tl.Captions.Language
	}
	if lang == "" {
		lang = "en"
	}
	model, code := a.whisperModel("captions", lang)
	if model == "" {
		return code
	}
	work, err := filepath.Abs(filepath.Join(a.dir(), a.workDir()))
	if err == nil {
		err = os.MkdirAll(work, 0o755)
	}
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	words := map[string][]inspect.Word{}
	for _, c := range tl.Clips() {
		if _, done := words[c.File]; done || c.Kind != project.ClipMedia || !c.Audio {
			continue
		}
		abs, err := filepath.Abs(resolve(tl.Dir, c.File))
		if err != nil {
			return a.fail(exitProject, project.CodeMediaFile, err)
		}
		t, err := inspect.Transcribe(ctx, tools, abs, model, lang, work, compile.EncoderThreads)
		if err != nil {
			return a.transcribeFailed(err)
		}
		words[c.File] = t.Words
	}
	lines := inspect.CaptionLines(tl, words, lang)
	var srt strings.Builder
	if err := inspect.WriteSRT(&srt, lines); err != nil {
		return a.fail(exitProject, "write", err)
	}
	// Checked again, since the folder may have changed while transcribing.
	if err := checkSRTDestination(tl, dest, ""); err != nil {
		return a.fail(exitProject, "usage", err)
	}
	if err := writeFileAtomic(dest, []byte(srt.String())); err != nil {
		return a.fail(exitProject, "write", err)
	}
	return a.emit(map[string]any{"file": out, "lines": len(lines)})
}

// whisperModel returns the absolute path of the whisper model from --model or DALCY_WHISPER_MODEL, after checking
// the language and that the model can read it. When it cannot,
// it reports the problem and returns the exit code with an empty path.
func (a *app) whisperModel(command, lang string) (string, int) {
	if err := project.CheckLanguage(lang); err != nil {
		return "", a.fail(exitProject, "usage", err)
	}
	model := a.model
	if model == "" {
		model = os.Getenv("DALCY_WHISPER_MODEL")
	}
	if model == "" {
		return "", a.fail(exitProject, "usage", fmt.Errorf("%s needs a whisper model: pass --model or set DALCY_WHISPER_MODEL", command))
	}
	model, err := filepath.Abs(model)
	if err == nil {
		_, err = os.Stat(model)
	}
	if err != nil {
		return "", a.fail(exitProject, "usage", fmt.Errorf("whisper model: %w", err))
	}
	if err := inspect.CheckModel(model, lang); err != nil {
		return "", a.fail(exitProject, "usage", err)
	}
	return model, exitOK
}

// transcribeFailed reports a failed transcription; a missing whisper filter is a missing prerequisite.
func (a *app) transcribeFailed(err error) int {
	if errors.Is(err, inspect.ErrNoWhisper) {
		return a.fail(exitFFmpeg, "ffmpeg", err)
	}
	return a.ffmpegFailed(err)
}
