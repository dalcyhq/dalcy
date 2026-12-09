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

// Build compiles tl into a Plan whose graph is read from graphFile. tl must not be nil and must come from
// project.Load without errors.
func Build(tl *project.Timeline, graphFile string) (*Plan, error) {
	if len(tl.Tracks) != 1 || len(tl.Tracks[0].Clips) == 0 {
		return nil, errors.New("compile needs exactly one video track with clips")
	}
	clips := tl.Tracks[0].Clips

	args := []string{"-hide_banner", "-nostdin", "-y"}
	var graph, videoPads, audioPads strings.Builder
	for i, c := range clips {
		// Each clip has its own input without -ss, so the source is decoded from its first frame.
		args = append(args, "-i", fileArg(c.File))
		videoChain(&graph, tl, i, c)
		audioChain(&graph, tl, i, c)
		fmt.Fprintf(&videoPads, "[c%dv]", i)
		fmt.Fprintf(&audioPads, "[c%da]", i)
	}
	// Picture and sound are joined separately: each clip's sound already has the exact sample count of its
	// timeline frames, so concat must not pad either stream to the length of the other.
	fmt.Fprintf(&graph, "%sconcat=n=%d:v=1:a=0[outv];\n", videoPads.String(), len(clips))
	fmt.Fprintf(&graph, "%sconcat=n=%d:v=0:a=1[outa]\n", audioPads.String(), len(clips))

	out := fileArg(tl.Output.File)
	args = append(args,
		"-/filter_complex", graphFile,
		"-map", "[outv]", "-map", "[outa]",
		"-c:v", "libx264", "-preset", tl.Output.Preset, "-crf", strconv.Itoa(tl.Output.CRF),
		"-pix_fmt", "yuv420p", "-r", strconv.Itoa(tl.FPS),
		"-c:a", tl.Output.AudioCodec, "-b:a", tl.Output.AudioBitrate, "-ar", strconv.Itoa(tl.AudioRate),
		"-movflags", "+faststart",
		"-progress", "pipe:1", "-nostats",
		out,
	)
	return &Plan{Graph: graph.String(), Args: args, Output: out, Frames: tl.Frames()}, nil
}

// videoChain converts the source to the output rate, selects the clip's frames by number and fits them inside the
// output size.
func videoChain(g *strings.Builder, tl *project.Timeline, i int, c *project.PlacedClip) {
	// The first setpts puts the first picture frame at zero before fps rounds timestamps to the output grid.
	fmt.Fprintf(g, "[%d:v:0]setpts=PTS-STARTPTS,fps=%d,trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,", i, tl.FPS, c.In, c.Out)
	fmt.Fprintf(g, "scale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2:reset_sar=1,", tl.Width, tl.Height)
	fmt.Fprintf(g, "pad=%d:%d:-1:-1:black,setsar=1,format=yuv420p[c%dv];\n", tl.Width, tl.Height, i)
}

// audioChain gives the clip's sound, or silence, with exactly the samples of the clip's timeline frames.
func audioChain(g *strings.Builder, tl *project.Timeline, i int, c *project.PlacedClip) {
	length := SampleAt(c.End(), tl.FPS, tl.AudioRate) - SampleAt(c.Start, tl.FPS, tl.AudioRate)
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
	start := SampleAt(c.In, tl.FPS, tl.AudioRate)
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

// fileArg keeps ffmpeg from reading a relative file name as an option or a protocol.
func fileArg(path string) string {
	if !filepath.IsAbs(path) && (strings.HasPrefix(path, "-") || strings.Contains(path, ":")) {
		return "." + string(filepath.Separator) + path
	}
	return path
}
