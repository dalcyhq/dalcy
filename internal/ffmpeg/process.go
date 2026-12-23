package ffmpeg

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"sync/atomic"
	"time"
)

// FFmpeg can spin forever in one of its own threads, for example after a failed allocation, while the others wait
// for it. It then never exits, and one SIGTERM does not end it. Every ffmpeg and ffprobe run therefore goes through
// Start, which kills a process that stops making progress and, on Linux, one whose dalcy has died.

// EnvStallTimeout names the environment variable that sets how long ffmpeg or ffprobe may run without progress
// before dalcy kills it, as a Go duration such as "30m". "0" removes the limit.
const EnvStallTimeout = "DALCY_STALL_TIMEOUT"

// DefaultStallTimeout is the limit when EnvStallTimeout is not set.
const DefaultStallTimeout = 10 * time.Minute

// stallChecks is how many times in one limit a process is checked. It is killed after that many checks in a row
// without progress, so that time during which dalcy itself was suspended does not count.
const stallChecks = 20

// minRead is how much a process must read within the limit for the reading to count as progress. A runtime that
// only looks at a few system files now and then does not reach it.
const minRead = 64 << 10

// ErrStalled reports a process that dalcy killed because it made no progress.
var ErrStalled = errors.New("made no progress")

func stallTimeout() (time.Duration, error) {
	v := os.Getenv(EnvStallTimeout)
	if v == "" {
		return DefaultStallTimeout, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s=%s is not a duration such as 30m, or 0 for no limit", EnvStallTimeout, v)
	}
	return d, nil
}

// Process is a started ffmpeg or ffprobe.
type Process struct {
	cmd   *exec.Cmd
	limit time.Duration
	// moved counts the signs of progress that reach dalcy: output bytes, or changes of `-progress` values.
	moved   atomic.Uint64
	stalled atomic.Bool
	done    chan struct{}
}

// Start starts cmd, which must not have been started. Call Wait from the same goroutine.
//
// Progress is output that dalcy receives from cmd.Stdout and, on Linux, bytes the process reads. Stderr is not
// counted, since ffmpeg can keep printing statistics while it is stuck. Where neither can be seen, there is no
// limit.
func Start(cmd *exec.Cmd) (*Process, error) {
	p := &Process{cmd: cmd}
	limit, err := stallTimeout()
	if err != nil {
		return nil, err
	}
	counted := false
	switch w := cmd.Stdout.(type) {
	case nil, *os.File:
		// A file or the pipe of StdoutPipe goes to the process itself: dalcy does not see the bytes.
	case *progressWriter:
		w.moved, counted = &p.moved, true
	default:
		cmd.Stdout, counted = &countingWriter{w: w, moved: &p.moved}, true
	}
	if counted || canSeeReads {
		p.limit = limit
	}
	// The kernel ties the parent-death signal to the thread that starts the process.
	runtime.LockOSThread()
	dieWithParent(cmd)
	if err := cmd.Start(); err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	p.done = make(chan struct{})
	if p.limit > 0 {
		go p.watch()
	}
	return p, nil
}

// Wait waits for the process as exec.Cmd.Wait does. The error of a process killed for lack of progress matches
// ErrStalled.
func (p *Process) Wait() error {
	err := p.cmd.Wait()
	close(p.done)
	runtime.UnlockOSThread()
	if err != nil && p.stalled.Load() {
		return fmt.Errorf("%w for %s and was killed (%s sets the limit): %w", ErrStalled, p.limit, EnvStallTimeout, err)
	}
	return err
}

func (p *Process) watch() {
	tick := time.NewTicker(max(p.limit/stallChecks, time.Millisecond))
	defer tick.Stop()
	var moved, read uint64
	for quiet := 0; quiet < stallChecks; {
		select {
		case <-p.done:
			return
		case <-tick.C:
		}
		m, r := p.moved.Load(), bytesRead(p.cmd.Process.Pid)
		if m == moved && r < read+minRead {
			quiet++
			continue
		}
		moved, read, quiet = m, r, 0
	}
	p.stalled.Store(true)
	// The process may have just exited; there is then nothing to kill.
	_ = p.cmd.Process.Kill()
}

// Run is exec.Cmd.Run through Start.
func Run(cmd *exec.Cmd) error {
	p, err := Start(cmd)
	if err != nil {
		return err
	}
	return p.Wait()
}

// Output is exec.Cmd.Output through Start: it returns the standard output, and when cmd.Stderr is nil the
// *exec.ExitError of a failed run carries the standard error.
func Output(cmd *exec.Cmd) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	captured := cmd.Stderr == nil
	if captured {
		cmd.Stderr = &stderr
	}
	err := Run(cmd)
	var ee *exec.ExitError
	if captured && errors.As(err, &ee) {
		ee.Stderr = stderr.Bytes()
	}
	return stdout.Bytes(), err
}

// NullOutput runs an ffmpeg that writes no output file and nothing to stdout, such as one with `-f null -`, and
// returns its standard error. It asks ffmpeg for `-progress` lines, without which only the input it reads would count
// as progress, and a small input is read long before the run ends.
func NullOutput(cmd *exec.Cmd) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Args = slices.Insert(cmd.Args, 1, progressArgs...)
	cmd.Stdout = &progressWriter{}
	cmd.Stderr = &stderr
	err := Run(cmd)
	return stderr.Bytes(), err
}

type countingWriter struct {
	w     io.Writer
	moved *atomic.Uint64
}

func (w *countingWriter) Write(b []byte) (int, error) {
	w.moved.Add(uint64(len(b)))
	return w.w.Write(b)
}
