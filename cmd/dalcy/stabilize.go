package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// stabDir is the directory under the working directory that holds the analyses of stabilized clips.
const stabDir = "stab"

// stabilize runs the first pass of every `stabilize` effect that has no analysis yet and sets each clip's Analysis. An
// analysis is a file named by what it was made from (the bytes of the media, the frames analyzed, the detection
// options and the ffmpeg version) and by its own SHA-256, so the graph that names it changes whenever it does. The
// code is the exit code when it fails.
func (a *app) stabilize(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) int {
	keys, err := analysisKeys(tools, tl)
	if err != nil {
		return a.fail(exitProject, "stabilize", err)
	}
	for _, k := range keys {
		if code := a.analyze(ctx, tools, tl, k.clip, k.key); code != exitOK {
			return code
		}
	}
	// A stabilized clip's seek is checked once its analysis exists.
	if !tl.FullDecode {
		a.checkSeeks(ctx, tools, a.prober, tl)
	}
	return exitOK
}

// readAnalyses sets the Analysis of every stabilized clip whose analysis a render already made, and runs no first pass:
// verify measures the file a render wrote, so it reads the analysis that render used. A clip with none keeps no analysis.
func (a *app) readAnalyses(tools *ffmpeg.Tools, tl *project.Timeline) int {
	keys, err := analysisKeys(tools, tl)
	if err != nil {
		return a.fail(exitProject, "stabilize", err)
	}
	for _, k := range keys {
		k.clip.Analysis = findAnalysis(tl, k.key)
	}
	return exitOK
}

// clipKey is a stabilized clip and the key its analysis is named by.
type clipKey struct {
	clip *project.PlacedClip
	key  string
}

// analysisKeys returns every stabilized clip of tl, in order, with the key of its analysis.
func analysisKeys(tools *ffmpeg.Tools, tl *project.Timeline) ([]clipKey, error) {
	var keys []clipKey
	media := map[string]string{}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if c.Stabilize == nil {
				continue
			}
			sum, ok := media[c.File]
			if !ok {
				var err error
				if sum, err = fileSHA256(resolve(tl.Dir, c.File)); err != nil {
					return nil, err
				}
				media[c.File] = sum
			}
			key := sha256.Sum256([]byte(sum + "\n" + tools.Version + "\n" + compile.StabilizeKey(tl, c)))
			keys = append(keys, clipKey{c, hex.EncodeToString(key[:8])})
		}
	}
	return keys, nil
}

// findAnalysis returns the analysis made under key in the working directory, or nil when there is none. A file whose
// bytes no longer match its name does not count.
func findAnalysis(tl *project.Timeline, key string) *project.Analysis {
	dir := filepath.Join(workDir, stabDir)
	entries, _ := os.ReadDir(filepath.Join(tl.Dir, dir))
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), key+"-") || !strings.HasSuffix(e.Name(), ".trf") {
			continue
		}
		sum, err := fileSHA256(filepath.Join(tl.Dir, dir, e.Name()))
		if err == nil && e.Name() == key+"-"+sum[:16]+".trf" {
			return &project.Analysis{File: filepath.Join(dir, e.Name()), SHA256: sum}
		}
	}
	return nil
}

// analyze finds the analysis of c made under key, or runs the first pass to make it.
func (a *app) analyze(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip, key string) int {
	if c.Analysis = findAnalysis(tl, key); c.Analysis != nil {
		return exitOK
	}
	dir := filepath.Join(workDir, stabDir)
	if err := os.MkdirAll(filepath.Join(tl.Dir, dir), 0o755); err != nil {
		return a.fail(exitProject, "write", err)
	}

	work, err := os.MkdirTemp(filepath.Join(tl.Dir, dir), "run-")
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	defer func() { _ = os.RemoveAll(work) }()
	rel := filepath.Join(dir, filepath.Base(work))
	result := filepath.Join(rel, "motion.trf")
	plan := compile.Analysis(tl, c, filepath.Join(rel, "graph.txt"), result)
	if err := writePlan(plan, filepath.Join(tl.Dir, rel, "graph.txt"), filepath.Join(tl.Dir, result)); err != nil {
		return a.fail(exitProject, "write", err)
	}
	if err := tools.Run(ctx, tl.Dir, plan.Args, filepath.Join(tl.Dir, rel, "ffmpeg.log"), nil); err != nil {
		return a.ffmpegFailed(err)
	}
	sum, err := fileSHA256(filepath.Join(tl.Dir, result))
	if err != nil {
		return a.fail(exitFFmpeg, "stabilize", fmt.Errorf("the analysis of %s wrote no motion file: %w", c.Name(), err))
	}
	name := filepath.Join(dir, key+"-"+sum[:16]+".trf")
	if err := os.Rename(filepath.Join(tl.Dir, result), filepath.Join(tl.Dir, name)); err != nil {
		return a.fail(exitProject, "write", err)
	}
	c.Analysis = &project.Analysis{File: name, SHA256: sum}
	return exitOK
}

// fileSHA256 returns the hex SHA-256 of a file's bytes.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("failed to open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("failed to read %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
