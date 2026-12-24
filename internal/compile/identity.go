package compile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// Key names what plan writes: the SHA-256 of the FFmpeg that runs it, its arguments and its filter graph. Two plans with
// one key write the same file if the files they read have the same bytes.
func (p *Plan) Key(tool string) string {
	h := sha256.New()
	fmt.Fprintf(h, "tool %q\nargs %q\ngraph %q\n", tool, p.Args, p.Graph)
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
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintf(&sb, "file %q %d %d\n", name, files[name].Size, files[name].ModTime)
	}
	return sb.String()
}
