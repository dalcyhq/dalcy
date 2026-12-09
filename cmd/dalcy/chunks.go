package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// chunkJob is one ffmpeg run of a chunked render: the picture of one window, or the sound of the whole timeline.
// The run writes tmp and renames it to final when it succeeds, so a final file is always whole.
type chunkJob struct {
	label            string
	args             []string
	graph, graphText string
	log              string
	tmp, final       string
}

// chunkedRender renders the picture in a.chunks parts and the sound in one pass, then joins them without encoding
// the picture again. A part whose final file exists from an earlier run is not rendered again; its name holds a hash
// of everything it was made from.
func (a *app) chunkedRender(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, windows []compile.Window,
	loudness *compile.Loudness, output string, log string) error {
	dir, err := filepath.Abs(tl.Dir)
	if err != nil {
		return err
	}
	common, err := a.chunkIdentity(tl, loudness)
	if err != nil {
		return err
	}
	chunks := filepath.Join(a.workDir(), "chunks")
	if err := os.MkdirAll(resolve(dir, chunks), 0o755); err != nil {
		return fmt.Errorf("failed to create %s: %w", chunks, err)
	}

	var jobs []chunkJob
	add := func(label, ext string, o compile.Options) error {
		graph := filepath.Join(chunks, label+".graph.txt")
		o.Output = "placeholder" + ext
		plan, err := compile.Build(tl, graph, o)
		if err != nil {
			return err
		}
		// The last argument is the output, which is named from the hash of the rest.
		sum := sha256.New()
		sum.Write([]byte(common + plan.Graph))
		sum.Write([]byte(strings.Join(plan.Args[:len(plan.Args)-1], "\x00")))
		name := filepath.Join(chunks, hex.EncodeToString(sum.Sum(nil))[:20])
		job := chunkJob{label: label, graph: graph, graphText: plan.Graph, log: filepath.Join(chunks, label+".log"),
			final: name + ext, tmp: name + ".part" + ext}
		job.args = append(plan.Args[:len(plan.Args)-1:len(plan.Args)-1], job.tmp)
		jobs = append(jobs, job)
		return nil
	}
	if err := add("sound", ".m4a", compile.Options{Part: compile.PartSound, Loudness: loudness}); err != nil {
		return err
	}
	for i, w := range windows {
		if err := add(fmt.Sprintf("part-%d", i), ".ts", compile.Options{Part: compile.PartPicture, Window: w}); err != nil {
			return err
		}
	}

	if err := a.runChunkJobs(ctx, tools, dir, jobs); err != nil {
		return err
	}

	var list strings.Builder
	for _, j := range jobs[1:] {
		fmt.Fprintf(&list, "file '%s'\n", filepath.Base(j.final))
	}
	listFile := filepath.Join(chunks, "join.txt")
	if err := os.WriteFile(resolve(dir, listFile), []byte(list.String()), 0o644); err != nil {
		return fmt.Errorf("failed to write the join list: %w", err)
	}
	args := []string{"-hide_banner", "-nostdin", "-y", "-f", "concat", "-i", listFile, "-i", jobs[0].final,
		"-map", "0:v:0", "-map", "1:a:0", "-c", "copy", "-movflags", "+faststart", "-progress", "pipe:1", "-nostats", output}
	if err := tools.Run(ctx, tl.Dir, args, log, nil); err != nil {
		return err
	}
	for _, j := range jobs {
		os.Remove(resolve(dir, j.final))
	}
	return nil
}

// runChunkJobs runs the jobs a.jobs at a time. The first failure stops the rest; the parts that finished stay.
func (a *app) runChunkJobs(ctx context.Context, tools *ffmpeg.Tools, dir string, jobs []chunkJob) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first error
		slots = make(chan struct{}, max(a.jobs, 1))
	)
	// Jobs start in order, so that the first failure leaves the later ones unstarted.
	for _, j := range jobs {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			err := a.runChunkJob(ctx, tools, dir, j)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && first == nil {
				first = err
				cancel()
			}
		}()
	}
	wg.Wait()
	return first
}

func (a *app) runChunkJob(ctx context.Context, tools *ffmpeg.Tools, dir string, j chunkJob) error {
	if _, err := os.Stat(resolve(dir, j.final)); err == nil {
		a.progress("%s: done in an earlier run", j.label)
		return nil
	}
	if err := os.WriteFile(resolve(dir, j.graph), []byte(j.graphText), 0o644); err != nil {
		return fmt.Errorf("failed to write the filter graph of %s: %w", j.label, err)
	}
	if err := tools.Run(ctx, dir, j.args, j.log, nil); err != nil {
		os.Remove(resolve(dir, j.tmp))
		return err
	}
	if err := os.Rename(resolve(dir, j.tmp), resolve(dir, j.final)); err != nil {
		return fmt.Errorf("failed to finish %s: %w", j.label, err)
	}
	a.progress("%s: rendered", j.label)
	return nil
}

var progressMu sync.Mutex

func (a *app) progress(format string, args ...any) {
	if a.json {
		return
	}
	progressMu.Lock()
	defer progressMu.Unlock()
	fmt.Fprintf(a.stderr, format+"\n", args...)
}

// chunkIdentity is the part of a part's name that the graph and arguments do not hold: the bytes of the project and the
// size and time of every file it reads. A file whose bytes change without either leaves a stale part.
func (a *app) chunkIdentity(tl *project.Timeline, loudness *compile.Loudness) (string, error) {
	b, err := os.ReadFile(a.project)
	if err != nil {
		return "", fmt.Errorf("failed to read the project: %w", err)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%x\n%v\n", sha256.Sum256(b), loudness)
	files := map[string]struct{}{}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if c.File != "" {
				files[c.File] = struct{}{}
			}
		}
	}
	if tl.Captions != nil {
		files[tl.Captions.File] = struct{}{}
	}
	for f := range files {
		st, err := os.Stat(resolve(tl.Dir, f))
		if err != nil {
			return "", fmt.Errorf("failed to read %s: %w", f, err)
		}
		fmt.Fprintf(&sb, "%s %d %d\n", f, st.Size(), st.ModTime().UnixNano())
	}
	return sb.String(), nil
}
