//go:build !linux && !darwin

package ffmpeg

import (
	"io/fs"
)

// Stamp returns the stamp of the file st describes.
func Stamp(st fs.FileInfo) FileStamp {
	return FileStamp{Size: st.Size(), ModTime: st.ModTime().UnixNano()}
}
