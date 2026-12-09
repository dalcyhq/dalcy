package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// percent prints render progress as a percentage of the timeline frames.
type percent struct {
	w     io.Writer
	total int
	last  int
}

// Progress implements ffmpeg.ProgressReporter.
func (p *percent) Progress(frame int) {
	if p.total <= 0 {
		return
	}
	n := min(100, frame*100/p.total)
	if n == p.last {
		return
	}
	p.last = n
	fmt.Fprintf(p.w, "render %d%%\n", n)
}

func (a *app) ffmpegFailed(err error) int {
	var runErr *ffmpeg.RunError
	if !errors.As(err, &runErr) {
		return a.fail(exitFFmpeg, "ffmpeg", err)
	}
	return a.report(exitFFmpeg, []diagnostic{{
		Diagnostic: project.Diagnostic{Severity: project.SeverityError, Code: "ffmpeg", Message: runErr.Error()},
		Log:        runErr.LogPath,
		Tail:       runErr.Tail,
	}})
}
