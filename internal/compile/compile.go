// Package compile turns a resolved timeline into an FFmpeg filter graph and argument vector.
package compile

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// Plan is one FFmpeg run that renders a timeline. Args and the paths in it are relative to the project directory.
type Plan struct {
	// Graph is the filter graph, to be written to the graph file named in Args.
	Graph string
	// Args are the ffmpeg arguments, without the program name.
	Args []string
	// Output is the render's path as it appears in Args.
	Output string
	// Frames is the number of picture frames the run produces.
	Frames int
}

// DraftHeight is the picture height of a draft render.
const DraftHeight = 480

// Options selects what Build renders. The zero value is the whole timeline as the project describes it.
type Options struct {
	// Window is the part of the timeline to render. The zero value is all of it.
	Window Window
	// Draft scales the finished picture down to DraftHeight lines and encodes with the fastest preset.
	Draft bool
	// Output replaces the project's output file when not empty.
	Output string
}

// Window is a range of timeline frames; To is not included.
type Window struct{ From, To int }

// Build compiles tl into a Plan whose graph is read from graphFile. tl must not be nil and must come from
// project.Load without errors.
func Build(tl *project.Timeline, graphFile string, o Options) (*Plan, error) {
	segments, w, err := segmentsOf(tl, o.Window)
	if err != nil {
		return nil, err
	}

	var graph, audioPads strings.Builder
	picture := "outv"
	preset := tl.Output.Preset
	if o.Draft {
		preset = "ultrafast"
		if tl.Height > DraftHeight {
			picture = "fullv"
		}
	}
	args := inputArgs(segments)
	videoGraph(&graph, tl, segments, picture)
	// The picture is composed at the output size and only then scaled down.
	if picture != "outv" {
		fmt.Fprintf(&graph, "[%s]scale=-2:%d[outv];\n", picture, DraftHeight)
	}
	// Picture and sound are joined separately: each clip's sound already has the exact sample count of its
	// timeline frames, so concat must not pad either stream to the length of the other.
	for i, s := range segments {
		audioChain(&graph, tl, i, s)
		fmt.Fprintf(&audioPads, "[c%da]", i)
	}
	fmt.Fprintf(&graph, "%sconcat=n=%d:v=0:a=1[outa]\n", audioPads.String(), len(segments))

	output := o.Output
	if output == "" {
		output = tl.Output.File
	}
	out := FileArg(output)
	args = append(args,
		"-/filter_complex", graphFile,
		"-map", "[outv]", "-map", "[outa]",
		"-c:v", "libx264", "-preset", preset, "-crf", strconv.Itoa(tl.Output.CRF),
		"-pix_fmt", "yuv420p", "-r", strconv.Itoa(tl.FPS),
		"-c:a", tl.Output.AudioCodec, "-b:a", tl.Output.AudioBitrate, "-ar", strconv.Itoa(tl.AudioRate),
		"-movflags", "+faststart",
		"-progress", "pipe:1", "-nostats",
		out,
	)
	return &Plan{Graph: graph.String(), Args: args, Output: out, Frames: w.To - w.From}, nil
}

// Picture returns the ffmpeg input arguments and the filter chains that produce the window's frames, at the output
// size and rate, on the pad named label. It is the picture part of Build, for stills and sheets.
func Picture(tl *project.Timeline, w Window, label string) ([]string, string, error) {
	segments, _, err := segmentsOf(tl, w)
	if err != nil {
		return nil, "", err
	}
	var graph strings.Builder
	videoGraph(&graph, tl, segments, label)
	return inputArgs(segments), graph.String(), nil
}

// segment is the part of one clip that falls inside the window.
type segment struct {
	clip *project.PlacedClip
	// from and to are timeline frames inside the clip; to is not included.
	from, to int
}

func segmentsOf(tl *project.Timeline, w Window) ([]segment, Window, error) {
	if len(tl.Tracks) != 1 || len(tl.Tracks[0].Clips) == 0 {
		return nil, w, errors.New("compile needs exactly one video track with clips")
	}
	if w == (Window{}) {
		w.To = tl.Frames()
	}
	if w.From < 0 || w.From >= w.To || w.To > tl.Frames() {
		return nil, w, fmt.Errorf("frames %d-%d are not inside the timeline of %d frames", w.From, w.To, tl.Frames())
	}
	var out []segment
	for _, c := range tl.Tracks[0].Clips {
		from, to := max(w.From, c.Start), min(w.To, c.End())
		if from < to {
			out = append(out, segment{clip: c, from: from, to: to})
		}
	}
	return out, w, nil
}

// inputArgs opens one input per clip without -ss, so each source is decoded from its first frame.
func inputArgs(segments []segment) []string {
	args := []string{"-hide_banner", "-nostdin", "-y"}
	for _, s := range segments {
		args = append(args, "-i", FileArg(s.clip.File))
	}
	return args
}

// videoGraph converts each source to the output rate, selects its frames by number, fits them inside the output
// size and joins them.
func videoGraph(g *strings.Builder, tl *project.Timeline, segments []segment, label string) {
	var pads strings.Builder
	for i, s := range segments {
		in := s.clip.In + s.from - s.clip.Start
		// The first setpts puts the first picture frame at zero before fps rounds timestamps to the output grid.
		fmt.Fprintf(g, "[%d:v:0]setpts=PTS-STARTPTS,fps=%d,trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,", i, tl.FPS, in, in+s.to-s.from)
		fmt.Fprintf(g, "scale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2:reset_sar=1,", tl.Width, tl.Height)
		fmt.Fprintf(g, "pad=%d:%d:-1:-1:black,setsar=1,format=yuv420p[c%dv];\n", tl.Width, tl.Height, i)
		fmt.Fprintf(&pads, "[c%dv]", i)
	}
	fmt.Fprintf(g, "%sconcat=n=%d:v=1:a=0[%s];\n", pads.String(), len(segments), label)
}

// audioChain gives the segment's sound, or silence, with exactly the samples of its timeline frames.
func audioChain(g *strings.Builder, tl *project.Timeline, i int, s segment) {
	c := s.clip
	at := func(frame int) int64 { return SampleAt(frame, tl.FPS, tl.AudioRate) }
	length := at(s.to) - at(s.from)
	if !c.Audio {
		fmt.Fprintf(g, "anullsrc=r=%d:cl=stereo,atrim=end_sample=%d,aformat=sample_fmts=fltp[c%da];\n", tl.AudioRate, length, i)
		return
	}
	// Source frames are counted from the first video frame, so source sample 0 is the sample at that frame's time.
	// aresample pads or trims the sound to start there.
	var firstPTS int64
	if c.Info != nil && c.Info.Video != nil {
		firstPTS = int64(math.Round((c.Info.Video.StartTime - c.Info.StartTime) * float64(tl.AudioRate)))
	}
	// A segment that starts inside its clip takes the same samples there as a render of the whole timeline.
	start := at(c.In) + at(s.from) - at(c.Start)
	fmt.Fprintf(g, "[%d:a:0]aresample=%d:async=1:first_pts=%d,aformat=sample_fmts=fltp:channel_layouts=stereo,", i, tl.AudioRate, firstPTS)
	// apad comes before atrim: it fills the sound out to the clip's end when the source sound stops early, so the
	// trim has samples even when the clip starts after the sound has stopped.
	fmt.Fprintf(g, "apad=whole_len=%d,atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS[c%da];\n", start+length, start, start+length, i)
}

// SampleAt returns the audio sample at the start of the given frame: round(frame × rate / fps), halves up.
// Lengths are taken as differences of these positions, so adjacent pieces join without an extra sample.
func SampleAt(frame, fps, rate int) int64 {
	return (2*int64(frame)*int64(rate) + int64(fps)) / (2 * int64(fps))
}

// FileArg keeps ffmpeg from reading a relative file name as an option or a protocol.
func FileArg(path string) string {
	if !filepath.IsAbs(path) && (strings.HasPrefix(path, "-") || strings.Contains(path, ":")) {
		return "." + string(filepath.Separator) + path
	}
	return path
}
