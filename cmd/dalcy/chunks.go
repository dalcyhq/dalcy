package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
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

// checkChunkCodec refuses codecs whose parts cannot be joined into the output file without encoding again.
func checkChunkCodec(tl *project.Timeline) error {
	vc, _ := project.LookupVideo(tl.Output.VideoCodec)
	if tl.Output.Hardware != "" {
		return fmt.Errorf("--chunks cannot be used with output.video.hardware: parts encoded by %s are not shown to join exactly; "+
			"render in one pass or remove hardware", vc.NVENC.Encoder)
	}
	ac, _ := project.LookupAudio(tl.Output.AudioCodec)
	return project.ChunkRefusal(vc, ac, tl.Output.Container)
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
	common, err := a.chunkIdentity(tools, tl, loudness)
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
	ac, _ := project.LookupAudio(tl.Output.AudioCodec)
	if err := add("sound", ac.ChunkSound, compile.Options{Part: compile.PartSound, Loudness: loudness}); err != nil {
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
	// Each part's encoder writes the colour tags of the part's first frame, and a join whose tags change makes FFmpeg
	// rebuild its filters and lose frames. A part whose tags differ from part-0's, the tags of a single pass, is
	// rendered again with part-0's tags and joined in its place.
	first, err := partTags(ctx, tools, dir, jobs[1].final)
	parts, finals := len(jobs), []string{jobs[1].final}
	for i := 2; i < parts && err == nil; i++ {
		finals = append(finals, jobs[i].final)
		var tags string
		if tags, err = partTags(ctx, tools, dir, jobs[i].final); err == nil && tags != first {
			if err = add(jobs[i].label, ".ts", compile.Options{Part: compile.PartPicture, Window: windows[i-1], Tags: first}); err == nil {
				finals[i-1] = jobs[len(jobs)-1].final
			}
		}
	}
	if err != nil {
		return err
	}
	if err := a.runChunkJobs(ctx, tools, dir, jobs[parts:]); err != nil {
		return err
	}

	var list strings.Builder
	for _, f := range finals {
		fmt.Fprintf(&list, "file '%s'\n", filepath.Base(f))
	}
	listFile := filepath.Join(chunks, "join.txt")
	if err := os.WriteFile(resolve(dir, listFile), []byte(list.String()), 0o644); err != nil {
		return fmt.Errorf("failed to write the join list: %w", err)
	}
	args := []string{"-hide_banner", "-nostdin", "-y", "-f", "concat", "-i", listFile, "-i", jobs[0].final,
		"-map", "0:v:0", "-map", "1:a:0", "-c", "copy"}
	// QuickTime and Safari play H.265 in MP4 only under the hvc1 tag, which MPEG-TS parts do not carry.
	if vc, _ := project.LookupVideo(tl.Output.VideoCodec); vc.MP4Tag != "" && strings.EqualFold(filepath.Ext(output), ".mp4") {
		args = append(args, "-tag:v", vc.MP4Tag)
	}
	args = append(args, "-movflags", "+faststart", "-progress", "pipe:1", "-nostats", output)
	// The join is made beside the output and published only when it checks out, so a failure leaves an earlier output.
	// The stage is created with the final mode, and its name is unique, so no file that exists is overwritten.
	ext := filepath.Ext(output)
	reserved, err := createTemp(resolve(dir, output), strings.TrimSuffix(filepath.Base(output), ext)+".part-", ext)
	if err != nil {
		return fmt.Errorf("failed to reserve a file beside %s: %w", output, err)
	}
	if err := reserved.Close(); err != nil {
		_ = os.Remove(reserved.Name())
		return fmt.Errorf("failed to reserve a file beside %s: %w", output, err)
	}
	staged := filepath.Join(filepath.Dir(output), filepath.Base(reserved.Name()))
	args[len(args)-1] = staged
	if err := tools.Run(ctx, tl.Dir, args, log, nil); err != nil {
		_ = os.Remove(resolve(dir, staged))
		return err
	}
	if err := checkJoin(ctx, tools, dir, staged, tl, windows); err != nil {
		_ = os.Remove(resolve(dir, staged))
		return err
	}
	if err := os.Rename(resolve(dir, staged), resolve(dir, output)); err != nil {
		_ = os.Remove(resolve(dir, staged))
		return fmt.Errorf("failed to publish %s: %w", output, err)
	}
	for _, j := range jobs {
		_ = os.Remove(resolve(dir, j.final))
	}
	return nil
}

// partTags returns the colour tags of a part's picture stream as setparams options.
func partTags(ctx context.Context, tools *ffmpeg.Tools, dir, part string) (string, error) {
	out, err := ffmpeg.Output(exec.CommandContext(ctx, tools.FFprobe, "-v", "error", "-select_streams", "v:0", "-show_entries",
		"stream=color_range,color_space,color_primaries,color_transfer", "-of", "default=nw=1", resolve(dir, part)))
	if err != nil {
		return "", fmt.Errorf("failed to read the colour tags of %s: %w", part, err)
	}
	r := strings.NewReplacer("color_range=", "range=", "color_space=", "colorspace=", "color_transfer=", "color_trc=", "\n", ":")
	return strings.TrimSuffix(r.Replace(string(out)), ":"), nil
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
		_ = os.Remove(resolve(dir, j.tmp))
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

// chunkIdentity is the part of a part's name that the graph and arguments do not hold: the bytes of the project, the
// FFmpeg, and the stamp of every file the render reads. Where the system gives no full stamp, each run has its own, so
// that it renders every part.
func (a *app) chunkIdentity(tools *ffmpeg.Tools, tl *project.Timeline, loudness *compile.Loudness) (string, error) {
	b, err := os.ReadFile(a.project)
	if err != nil {
		return "", fmt.Errorf("failed to read the project: %w", err)
	}
	files, err := stampFiles(tl, projectFiles(tl))
	if err != nil {
		return "", err
	}
	id := compile.RenderIdentity(b, tools.Version, loudness, files)
	if !compile.Identified(files) {
		id += rand.Text()
	}
	return id, nil
}

// projectFiles returns every file that a render of tl may read. A name maps to true if only the inputs of clips read it.
func projectFiles(tl *project.Timeline) map[string]bool {
	names := map[string]bool{}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			names[c.File] = true
		}
	}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if project.FontIsFile(c.Font) {
				names[c.Font] = false
			}
			for _, g := range c.Grades {
				names[g.LUT] = false
			}
		}
	}
	for _, st := range tl.Steps {
		if st.Layer == nil {
			continue
		}
		for _, e := range st.Layer.Effects {
			names[e.LUT] = false
		}
	}
	for _, f := range slices.Concat(tl.TrackFiles, tl.MatteFiles) {
		names[f] = false
	}
	if tl.Captions != nil {
		names[tl.Captions.File] = false
		if project.FontIsFile(tl.Captions.Font) {
			names[tl.Captions.Font] = false
		}
	}
	delete(names, "")
	return names
}

func stampFiles(tl *project.Timeline, names map[string]bool) (map[string]ffmpeg.FileStamp, error) {
	files := make(map[string]ffmpeg.FileStamp, len(names))
	for f := range names {
		st, err := os.Stat(openedPath(tl.Dir, f))
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", f, err)
		}
		files[f] = ffmpeg.Stamp(st)
	}
	return files, nil
}

// previewFiles returns the files that a preview's plan is made from. Clip media that the plan has no input for are left
// out, so that an edit elsewhere in the program does not change the preview's key.
func previewFiles(tl *project.Timeline, plan *compile.Plan) map[string]bool {
	names := projectFiles(tl)
	maps.DeleteFunc(names, func(f string, clipOnly bool) bool {
		return clipOnly && !plan.Reads(f)
	})
	return names
}

// previewKey is the key of a preview's plan.
func previewKey(tools *ffmpeg.Tools, tl *project.Timeline, plan *compile.Plan) (string, error) {
	files, err := stampFiles(tl, previewFiles(tl, plan))
	if err != nil {
		return "", err
	}
	return plan.Key(tools.Version, files), nil
}

// openedPath joins a path to the directory it is opened from. Except on Windows, where the system does the same, it does
// not take dir/.. out of the path: that leads elsewhere when dir is a link.
func openedPath(dir, path string) string {
	if filepath.IsAbs(path) || runtime.GOOS == "windows" {
		return resolve(dir, path)
	}
	return dir + string(filepath.Separator) + path
}

// previewInputs returns the absolute paths, sorted, of the project file and of the files that a preview's plan is made
// from, each a path that leads to the file the run opened: see openedPath.
func (a *app) previewInputs(tl *project.Timeline, plan *compile.Plan) ([]string, error) {
	file, err := filepath.Abs(a.project)
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		file = openedPath(cwd, a.project)
	}
	dir, err := filepath.Abs(tl.Dir)
	if err != nil {
		return nil, err
	}
	inputs := []string{file}
	for f := range previewFiles(tl, plan) {
		inputs = append(inputs, openedPath(dir, f))
	}
	slices.Sort(inputs)
	return slices.Compact(inputs), nil
}

// chunkLock takes the lock of the work directory's chunked render, which refuses a second run there: parts, graphs and
// the join list are shared by name. The lock is a file created only if it does not exist and holding the owner's
// process ID. It is not taken over: a run that ends without removing it leaves it, and the refusal says to delete it
// once that process is gone. release removes it.
func chunkLock(path string) (release func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("failed to create %s: %w", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, os.ErrExist) {
		owner, _ := os.ReadFile(path)
		return nil, fmt.Errorf("another chunked render holds %s (process %s); delete it if that process is gone",
			path, strings.TrimSpace(string(owner)))
	}
	if err != nil {
		return nil, fmt.Errorf("failed to take the chunk lock %s: %w", path, err)
	}
	_, werr := fmt.Fprintf(f, "%d\n", os.Getpid())
	if cerr := errors.Join(werr, f.Close()); cerr != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("failed to write %s: %w", path, cerr)
	}
	return func() { _ = os.Remove(path) }, nil
}

// checkPartLength refuses a window of less than two seconds. FFmpeg's concat reader estimates the length of a part
// from its packets, and it compresses the time of a part of a few frames.
func checkPartLength(tl *project.Timeline, windows []compile.Window) error {
	for i, w := range windows {
		if w.To-w.From < 2*tl.FPS {
			return fmt.Errorf("chunks %d gives part %d only %d frames (%.2f s); each part needs at least 2 seconds, %d frames",
				len(windows), i, w.To-w.From, float64(w.To-w.From)/float64(tl.FPS), 2*tl.FPS)
		}
	}
	return nil
}

// checkJoin compares the joined file with the parts it was made from and names the parts when they differ. It checks the
// picture's packet count and its duration to within one frame; it does not check each frame's time.
func checkJoin(ctx context.Context, tools *ffmpeg.Tools, dir, output string, tl *project.Timeline,
	windows []compile.Window) error {
	out, err := ffmpeg.Output(exec.CommandContext(ctx, tools.FFprobe, "-v", "error", "-count_packets", "-select_streams", "v:0",
		"-show_entries", "stream=nb_read_packets,duration", "-of", "json", resolve(dir, output)))
	if err != nil {
		return fmt.Errorf("failed to read the joined file: %w", err)
	}
	var got struct {
		Streams []struct {
			Packets  string `json:"nb_read_packets"`
			Duration string `json:"duration"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &got); err != nil || len(got.Streams) != 1 {
		return fmt.Errorf("failed to read the joined file: no picture stream")
	}
	frames := windows[len(windows)-1].To
	packets, _ := strconv.Atoi(got.Streams[0].Packets)
	duration, _ := strconv.ParseFloat(got.Streams[0].Duration, 64)
	want := float64(frames) / float64(tl.FPS)
	if packets == frames && math.Abs(duration-want) <= 1/float64(tl.FPS) {
		return nil
	}
	var parts []string
	for i, w := range windows {
		parts = append(parts, fmt.Sprintf("part-%d frames %d-%d", i, w.From, w.To))
	}
	return fmt.Errorf("the joined file %s has %d picture frames and lasts %.3f s; its parts have %d frames and last %.3f s (%s)",
		output, packets, duration, frames, want, strings.Join(parts, ", "))
}
