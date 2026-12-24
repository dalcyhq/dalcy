package ffmpeg

import (
	"io/fs"
	"syscall"
)

// Stamp returns the stamp of the file st describes.
func Stamp(st fs.FileInfo) FileStamp {
	s := FileStamp{Size: st.Size(), ModTime: st.ModTime().UnixNano()}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		s.ChangeTime, s.Inode = syscall.TimespecToNsec(sys.Ctimespec), sys.Ino
	}
	return s
}
