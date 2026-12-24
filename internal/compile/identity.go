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

// Key names what plan writes: the SHA-256 of the FFmpeg that runs it, its arguments, its filter graph and the size and
// modification time of every file it reads. Two plans with one key write the same file, unless a file's bytes changed
// without either.
func (p *Plan) Key(tool string, files map[string]FileStamp) string {
	h := sha256.New()
	fmt.Fprintf(h, "tool %q\nargs %q\ngraph %q\n", tool, p.Args, p.Graph)
	writeStamps(h, files)
	return hex.EncodeToString(h.Sum(nil))
}

// FileStamp is the size and modification time of a file that a render reads.
type FileStamp struct{ Size, ModTime int64 }

// RenderIdentity encodes what a part of a chunked render was made from, apart from its filter graph and arguments:
// the project's bytes, the FFmpeg that renders it, the loudness measured for it (nil if none) and every file it reads.
// The encoding lists the files in name order, so the same inputs always give the same text.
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
		fmt.Fprintf(w, "file %q %d %d\n", name, files[name].Size, files[name].ModTime)
	}
}
