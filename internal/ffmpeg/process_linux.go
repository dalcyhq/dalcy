package ffmpeg

import (
	"bytes"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const canSeeReads = true

// dieWithParent has the kernel kill the process when dalcy dies, however it dies.
func dieWithParent(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}

// bytesRead returns the bytes the process has read so far, or 0 when the kernel does not say.
func bytesRead(pid int) uint64 {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/io")
	if err != nil {
		return 0
	}
	line, _, _ := bytes.Cut(b, []byte("\n"))
	n, _ := strconv.ParseUint(string(bytes.TrimPrefix(line, []byte("rchar: "))), 10, 64)
	return n
}
