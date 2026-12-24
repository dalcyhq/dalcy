package compile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// Key names what plan writes: the SHA-256 of the FFmpeg that runs it, its arguments, its filter graph and the
// stamp of every file it reads. Two plans with one key write the same file, unless a file's bytes changed and its stamp
// did not. The key is empty if a file has no inode, since such a stamp may not change with the file.
func (p *Plan) Key(tool string, files map[string]FileStamp) string {
	if !Identified(files) {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "tool %q\nargs %q\ngraph %q\n", tool, p.Args, p.Graph)
	writeStamps(h, files)
	return hex.EncodeToString(h.Sum(nil))
}

// FileStamp tells a file that a render reads from the one that was at its path before. ChangeTime and Inode are zero on
// systems other than Linux and macOS. The times are Unix nanoseconds.
type FileStamp struct {
	Size, ModTime, ChangeTime int64
	Inode                     uint64
}

// Identified reports whether every stamp has an inode. One without may stay the same when the file is replaced.
func Identified(files map[string]FileStamp) bool {
	for _, s := range files {
		if s.Inode == 0 {
			return false
		}
	}
	return true
}

// RenderIdentity encodes what a part of a chunked render was made from, apart from its filter graph and arguments:
// the project's bytes, the FFmpeg that renders it, the loudness measured for it (nil if none) and the stamp of
// every file it reads. The encoding lists the files in name order, so the same inputs always give
// the same text.
func RenderIdentity(project []byte, tool string, loudness *Loudness, files map[string]FileStamp) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "project %x\ntool %s\n", project, tool)
	if loudness != nil {
		fmt.Fprintf(&sb, "loudness %+v\n", *loudness)
	}
	writeStamps(&sb, files)
	return sb.String()
}

func writeStamps(w io.Writer, files map[string]FileStamp) {
	for _, name := range slices.Sorted(maps.Keys(files)) {
		s := files[name]
		fmt.Fprintf(w, "file %q %d %d %d %d\n", name, s.Size, s.ModTime, s.ChangeTime, s.Inode)
	}
}
