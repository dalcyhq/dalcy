package project

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

// StarterClip is a clip that Starter placed.
type StarterClip struct {
	ID     string `json:"id"`
	Media  string `json:"media"`
	Frames int    `json:"frames"`
}

// Starter returns a project file for the media in dir, and the clips it places. With files it uses those, relative to
// dir, in the order given; otherwise it uses the files of dir that probe as media, in name order. Each video file
// becomes a clip of the whole file on the track `main`, and each audio file one on the track `audio`; images are listed
// in `media` and not placed. Without out, the output file is known (the previous project's) or the first of out.mp4,
// out-2.mp4, ... that does not exist; a scan leaves known out of the sources. The clips are named clip-1, clip-2 and so on, in that order.
func Starter(ctx context.Context, prober Prober, dir string, files []string, size, out, known string) ([]byte, []StarterClip, error) {
	scan := len(files) == 0
	if scan {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, nil, err
		}
		for _, e := range entries {
			if e.Type().IsRegular() && !strings.HasPrefix(e.Name(), ".") && !strings.HasSuffix(e.Name(), ".yaml") &&
				e.Name() != known {
				files = append(files, e.Name())
			}
		}
		sort.Strings(files)
	}
	type media struct {
		name, file string
		info       *ffmpeg.MediaInfo
	}
	var found []media
	used := map[string]bool{}
	for _, f := range files {
		info, err := prober.Probe(ctx, filepath.Join(dir, f))
		if err != nil {
			// A file found by scanning that is not media is not part of the project; a file that was named is an error.
			if scan {
				continue
			}
			return nil, nil, err
		}
		name := nameRe.ReplaceAllString(strings.TrimSuffix(f, filepath.Ext(f)), "_")
		for base, n := name, 2; used[name]; n++ {
			name = fmt.Sprintf("%s_%d", base, n)
		}
		used[name] = true
		found = append(found, media{name, filepath.ToSlash(f), info})
	}
	if out == "" {
		out = known
	}
	for n := 1; out == ""; n++ {
		// A name that is not a file yet, so that a render never overwrites one that is there, source or not.
		out = "out.mp4"
		if n > 1 {
			out = fmt.Sprintf("out-%d.mp4", n)
		}
		if _, err := os.Lstat(filepath.Join(dir, out)); err == nil {
			out = ""
		}
	}
	fps := 24
	auto := size == ""
	if auto {
		size = "1920x1080"
	}
	for _, m := range found {
		if v := m.info.Video; v != nil && !isImage(m.file) {
			if auto {
				w, h := v.DisplaySize()
				size = fmt.Sprintf("%dx%d", w&^1, h&^1)
			}
			fps = max(1, min(240, int(math.Round(v.FrameRate()))))
			break
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Starter project made by `dalcy init`: each clip plays a whole file. Edit it with ops.\nversion: %d\n\n", FormatVersion)
	fmt.Fprintf(&sb, "output:\n  file: %s\n  size: %s\n  fps: %d\n\nmedia:\n", scalar(out), scalar(size), fps)
	for _, m := range found {
		fmt.Fprintf(&sb, "  %s: %s\n", m.name, scalar(m.file))
	}
	var clips []StarterClip
	track := func(name, kind string, picture bool) {
		var lines []string
		for _, m := range found {
			v, a := m.info.Video, m.info.Audio
			var frames int
			switch {
			case picture && v != nil && !isImage(m.file):
				frames = v.FramesAt(fps)
			case !picture && v == nil && a != nil:
				frames = int(math.Floor(a.Duration * float64(fps)))
			default:
				continue
			}
			c := StarterClip{ID: fmt.Sprintf("clip-%d", len(clips)+1), Media: m.name, Frames: frames}
			clips = append(clips, c)
			lines = append(lines, fmt.Sprintf("      - {id: %s, media: %s, in: 0f, out: %df}\n", c.ID, c.Media, frames))
		}
		if len(lines) > 0 {
			fmt.Fprintf(&sb, "  - name: %s\n    kind: %s\n    clips:\n%s", name, kind, strings.Join(lines, ""))
		}
	}
	sb.WriteString("\ntracks:\n")
	track("main", KindVideo, true)
	if len(clips) == 0 {
		return nil, nil, fmt.Errorf("no video file in %s: a project needs a picture, so add one or name video files", dir)
	}
	track("audio", KindAudio, false)
	return []byte(sb.String()), clips, nil
}

var nameRe = regexp.MustCompile(`[^A-Za-z0-9_]`)

// scalar returns s as a YAML scalar that reads back as s.
func scalar(s string) string {
	b, err := yaml.Marshal(s)
	if err != nil || strings.Count(string(b), "\n") > 1 {
		return strconv.Quote(s)
	}
	return strings.TrimSpace(string(b))
}
