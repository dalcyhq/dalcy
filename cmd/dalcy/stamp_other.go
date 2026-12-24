//go:build !linux && !darwin

package main

import (
	"io/fs"

	"github.com/dalcyhq/dalcy/internal/compile"
)

func fileStamp(st fs.FileInfo) compile.FileStamp {
	return compile.FileStamp{Size: st.Size(), ModTime: st.ModTime().UnixNano()}
}
