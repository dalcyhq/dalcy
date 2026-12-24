package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// seekCheckVersion changes when the check compares something else, so that older cached results are not used.
const seekCheckVersion = 2

// checkSeeks lets a clip seek only when it shows the same frames with it. The file's timestamp at the seek point must
// be where the rate puts it; then five frames spread over the clip, made by the clip's own filters, are decoded from the
// seek point and from the start, and must hash the same. The second check costs a decode of the file up to the clip and
// through it, once: the result is kept in the project's probe cache.
func (a *app) checkSeeks(ctx context.Context, tools *ffmpeg.Tools, prober *ffmpeg.Prober, tl *project.Timeline) {
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			frame, ss, reason := compile.SeekStart(tl, c)
			if reason != "" || c.SeekOK || c.SeekRefusal != "" {
				continue
			}
			got, ok := prober.FramePTS(ctx, c.Info.Path, ss)
			if want := compile.SourceFrameTicks(tl, c.Info.Video, frame); !ok || got != c.Info.Video.FirstPTS+want {
				c.SeekRefusal = "the frame times at the seek point are not those of a constant rate"
				continue
			}
			if !a.seekCheck(ctx, tools, tl, c, frame) {
				c.SeekRefusal = "seek check failed"
				continue
			}
			c.SeekOK = true
		}
	}
}

// seekCheck reports whether five frames of c are the same decoded from its seek point and from the start. A failure to
// run either decode counts as a difference.
func (a *app) seekCheck(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip, frame int) bool {
	cache := a.seekCheckCache(tl, c, frame)
	if b, err := os.ReadFile(cache); err == nil {
		return string(b) == "same"
	}
	var hashes [2][]byte
	for i, seeked := range []bool{true, false} {
		cmd := exec.CommandContext(ctx, tools.FFmpeg, compile.SeekCheckArgs(tl, c, seeked)...)
		cmd.Dir = tl.Dir
		out, err := ffmpeg.Output(cmd)
		if err != nil {
			return false
		}
		hashes[i] = out
	}
	same := len(hashes[0]) > 0 && bytes.Equal(hashes[0], hashes[1])
	result := "differs"
	if same {
		result = "same"
	}
	// A cache that cannot be written only costs the next run the same check.
	if os.MkdirAll(filepath.Dir(cache), 0o755) == nil {
		_ = os.WriteFile(cache, []byte(result), 0o644)
	}
	return same
}

// seekCheckCache names the file that keeps the result for the clip's file, the seek, and what the frames pass through.
func (a *app) seekCheckCache(tl *project.Timeline, c *project.PlacedClip, frame int) string {
	path := c.Info.Path
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	stamp := ffmpeg.Stamp(st)
	if !stamp.Identified() {
		return ""
	}
	abs, _ := filepath.Abs(path)
	// The revision names the project's bytes, which decide the clip's filters; the analysis is one of their inputs.
	analysis := ""
	if c.Analysis != nil {
		analysis = c.Analysis.SHA256
	}
	h := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s\x00%+v\x00%s\x00%s\x00%d\x00%s", seekCheckVersion, abs, stamp,
		tl.Revision, c.Path, frame, analysis))
	return filepath.Join(a.dir(), a.workDir(), "probe", "seek-"+hex.EncodeToString(h[:16]))
}
