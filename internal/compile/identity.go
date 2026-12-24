package compile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

// Key names what plan writes: the SHA-256 of the FFmpeg that runs it, its arguments, its filter graph and the
// stamp of every file it reads. Two plans with one key write the same file, unless a file's bytes changed and its stamp
// did not. The key is empty if a file has no inode, since such a stamp may not change with the file.
func (p *Plan) Key(tool string, files map[string]ffmpeg.FileStamp) string {
	if !Identified(files) {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "tool %q\nargs %q\ngraph %q\n", tool, p.Args, p.Graph)
	writeStamps(h, files)
	return hex.EncodeToString(h.Sum(nil))
}

// Identified reports whether every stamp tells a replaced file from the old one.
func Identified(files map[string]ffmpeg.FileStamp) bool {
	for _, s := range files {
		if !s.Identified() {
			return false
		}
	}
	return true
}

// RenderIdentity encodes what a part of a chunked render was made from, apart from its filter graph and arguments:
// the project's bytes, the FFmpeg that renders it, the loudness measured for it (nil if none) and the stamp of
// every file it reads. The encoding lists the files in name order, so the same inputs always give
// the same text.
func RenderIdentity(project []byte, tool string, loudness *Loudness, files map[string]ffmpeg.FileStamp) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "project %x\ntool %s\n", project, tool)
	if loudness != nil {
		fmt.Fprintf(&sb, "loudness %+v\n", *loudness)
	}
	writeStamps(&sb, files)
	return sb.String()
}

func writeStamps(w io.Writer, files map[string]ffmpeg.FileStamp) {
	for _, name := range slices.Sorted(maps.Keys(files)) {
		s := files[name]
		fmt.Fprintf(w, "file %q %d %d %d %d\n", name, s.Size, s.ModTime, s.ChangeTime, s.Inode)
	}
}
