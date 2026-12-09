package ffmpeg

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

// Run runs ffmpeg with args in dir, writing its stderr to logPath. When args contain `-progress pipe:1`, progress
// lines on stdout are passed to progress, which may be nil.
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

	tail := &tailWriter{max: TailLines}
	cmd := exec.CommandContext(ctx, t.FFmpeg, args...)
	cmd.Dir = dir
	cmd.Stderr = io.MultiWriter(logFile, tail)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to open ffmpeg stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start ffmpeg: %w", err)
	}
	readProgress(stdout, progress)
	if err := cmd.Wait(); err != nil {
		return &RunError{Err: err, Tail: tail.lines(), LogPath: logPath}
	}
	return nil
}

// readProgress consumes `-progress` key=value lines until EOF.
func readProgress(r io.Reader, progress ProgressReporter) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if progress == nil {
			continue
		}
		v, ok := strings.CutPrefix(sc.Text(), "frame=")
		if !ok {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			progress.Progress(n)
		}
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
