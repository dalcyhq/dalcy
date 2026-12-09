package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dalcyhq/dalcy/internal/captions"
	"github.com/dalcyhq/dalcy/internal/project"
)

// importCaptions reads an .srt or .vtt file, refuses cues that overlap, end after the program or use markup dalcy does
// not draw, and writes the cues as the SRT the project burns in. Nothing is written when a cue is refused.
func (a *app) importCaptions(ctx context.Context, file string) int {
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(file)), ".")
	if format != "srt" && format != "vtt" {
		return a.fail(exitProject, "usage", fmt.Errorf("%s is not an .srt or .vtt file", file))
	}
	a.textOnly = true
	_, tl, _, code := a.load(ctx)
	if tl == nil {
		return code
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return a.fail(exitProject, "usage", err)
	}
	cues, err := captions.Parse(data, format)
	if err == nil {
		// The program ends at its last frame, rounded up to a millisecond.
		err = captions.Check(cues, (tl.Frames()*1000+tl.FPS-1)/tl.FPS)
	}
	if err != nil {
		return a.fail(exitProject, project.CodeInvalid, fmt.Errorf("%s: %w", file, err))
	}
	out := a.output
	if out == "" && tl.Captions != nil {
		out = tl.Captions.File
	}
	if out == "" {
		out = "captions.srt"
	}
	var srt bytes.Buffer
	if err := captions.WriteSRT(&srt, cues); err != nil {
		return a.fail(exitProject, "write", err)
	}
	if err := os.WriteFile(resolve(tl.Dir, out), srt.Bytes(), 0o644); err != nil {
		return a.fail(exitProject, "write", err)
	}
	return a.emit(map[string]any{"file": out, "cues": len(cues), "from_s": float64(cues[0].From) / 1000, "to_s": float64(cues[len(cues)-1].To) / 1000})
}
