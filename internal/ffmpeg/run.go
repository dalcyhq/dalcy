package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

// TailLines is the number of ffmpeg stderr lines a RunError keeps.
const TailLines = 20

// ProgressReporter receives the number of output frames ffmpeg has written so far.
type ProgressReporter interface {
	Progress(frame int)
}

// RunError reports a failed ffmpeg run with the end of its stderr and the path of the full log.
type RunError struct {
	Err     error
	Tail    []string
	LogPath string
}

func (e *RunError) Error() string {
	return fmt.Sprintf("ffmpeg failed: %s (log: %s)", e.Err, e.LogPath)
}

func (e *RunError) Unwrap() error { return e.Err }

// progressArgs has ffmpeg report on stdout how far it has come, which is what Start watches.
var progressArgs = []string{"-progress", "pipe:1"}

// Run runs ffmpeg with args in dir, writing its stderr to logPath. It adds `-progress pipe:1` when args have no
// `-progress`, and passes the frame numbers of the progress lines to progress, which may be nil. args must not write
// data to stdout.
func (t *Tools) Run(ctx context.Context, dir string, args []string, logPath string, progress ProgressReporter) error {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return fmt.Errorf("failed to create log directory: %w", err)
	}
	logFile, err := os.Create(logPath)
	if err != nil {
		return fmt.Errorf("failed to create ffmpeg log: %w", err)
	}
	// A failed close of the log does not change the result of the run.
	defer func() { _ = logFile.Close() }()

	if !slices.Contains(args, "-progress") {
		args = slices.Concat(progressArgs, args)
	}
	tail := &tailWriter{max: TailLines}
	cmd := exec.CommandContext(ctx, t.FFmpeg, args...)
	cmd.Dir = dir
	cmd.Stderr = io.MultiWriter(logFile, tail)
	cmd.Stdout = &progressWriter{report: progress}
	proc, err := Start(cmd)
	if err != nil {
		return fmt.Errorf("failed to start ffmpeg: %w", err)
	}
	if err := proc.Wait(); err != nil {
		return &RunError{Err: err, Tail: tail.lines(), LogPath: logPath}
	}
	return nil
}

// progressWriter reads the `-progress` key=value lines. It passes frame numbers to report, which may be nil, and
// counts a change of a value that grows as ffmpeg works as progress. ffmpeg repeats the lines while it is stuck.
type progressWriter struct {
	report  ProgressReporter
	moved   *atomic.Uint64
	partial []byte
	last    map[string]string
}

func (w *progressWriter) Write(p []byte) (int, error) {
	data := append(w.partial, p...)
	for {
		line, rest, found := bytes.Cut(data, []byte("\n"))
		if !found {
			break
		}
		w.line(strings.TrimSpace(string(line)))
		data = rest
	}
	w.partial = append(w.partial[:0], data...)
	return len(p), nil
}

func (w *progressWriter) line(s string) {
	key, value, found := strings.Cut(s, "=")
	if !found {
		return
	}
	switch key {
	case "frame", "out_time_us", "total_size":
	default:
		return
	}
	if w.last == nil {
		w.last = map[string]string{}
	}
	if w.last[key] != value {
		w.last[key] = value
		w.moved.Add(1)
	}
	if key != "frame" || w.report == nil {
		return
	}
	if n, err := strconv.Atoi(value); err == nil {
		w.report.Progress(n)
	}
}

// tailWriter keeps the last max complete lines written to it, plus any unterminated remainder.
type tailWriter struct {
	max     int
	buf     []string
	partial []byte
}

func (w *tailWriter) Write(p []byte) (int, error) {
	data := append(w.partial, p...)
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		w.buf = append(w.buf, strings.TrimRight(string(data[:i]), "\r"))
		if len(w.buf) > w.max {
			w.buf = w.buf[len(w.buf)-w.max:]
		}
		data = data[i+1:]
	}
	w.partial = append(w.partial[:0], data...)
	return len(p), nil
}

func (w *tailWriter) lines() []string {
	out := append([]string(nil), w.buf...)
	if len(w.partial) > 0 {
		out = append(out, string(w.partial))
	}
	if len(out) > w.max {
		out = out[len(out)-w.max:]
	}
	return out
}

// ExitCode returns the exit status of a failed run, or -1 when it is not known.
func ExitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}
