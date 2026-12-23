//go:build !linux

package ffmpeg

import "os/exec"

const canSeeReads = false

// dieWithParent does nothing: only Linux offers a parent-death signal.
func dieWithParent(*exec.Cmd) {}

func bytesRead(int) uint64 { return 0 }
