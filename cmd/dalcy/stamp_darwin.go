package main

import (
	"io/fs"
	"syscall"

	"github.com/dalcyhq/dalcy/internal/compile"
)

func fileStamp(st fs.FileInfo) compile.FileStamp {
	s := compile.FileStamp{Size: st.Size(), ModTime: st.ModTime().UnixNano()}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		s.ChangeTime, s.Inode = syscall.TimespecToNsec(sys.Ctimespec), sys.Ino
	}
	return s
}
