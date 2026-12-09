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
	// Window is the part of the timeline to render. The zero value is all of it, with any sound after the picture.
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
	w := o.Window
	sound := w
	if w == (Window{}) {
		w.To, sound.To = tl.Frames(), tl.SoundFrames()
	}
	if err := checkWindow(tl, w); err != nil {
		return nil, err
	}

	g := &graph{tl: tl}
	picture := "outv"
	preset := tl.Output.Preset
	if o.Draft {
		preset = "ultrafast"
		if tl.Height > DraftHeight {
			picture = "fullv"
		}
	}
	g.picture(w, picture)
	// The picture is composed at the output size and only then scaled down.
	if picture != "outv" {
		g.chain("[%s]scale=-2:%d[outv]", picture, DraftHeight)
	}
	g.sound(sound, "outa")

	output := o.Output
	if output == "" {
		output = tl.Output.File
	}
	out := FileArg(output)
	args := append(g.inputArgs(),
		"-/filter_complex", graphFile,
		"-map", "[outv]", "-map", "[outa]",
		"-c:v", "libx264", "-preset", preset, "-crf", strconv.Itoa(tl.Output.CRF),
		"-pix_fmt", "yuv420p", "-r", strconv.Itoa(tl.FPS),
		"-c:a", tl.Output.AudioCodec, "-b:a", tl.Output.AudioBitrate, "-ar", strconv.Itoa(tl.AudioRate),
		"-movflags", "+faststart",
		"-progress", "pipe:1", "-nostats",
		out,
	)
	return &Plan{Graph: g.String(), Args: args, Output: out, Frames: w.To - w.From}, nil
}

// Picture returns the ffmpeg input arguments and the filter chains that produce the window's frames, at the output
// size and rate, on the pad named label. It is the picture part of Build, for stills and sheets. The zero Window is
// the whole picture.
func Picture(tl *project.Timeline, w Window, label string) ([]string, string, error) {
	if w == (Window{}) {
		w.To = tl.Frames()
	}
	if err := checkWindow(tl, w); err != nil {
		return nil, "", err
	}
	g := &graph{tl: tl}
	g.picture(w, label)
	return g.inputArgs(), g.String(), nil
}

func checkWindow(tl *project.Timeline, w Window) error {
	if len(tl.Tracks) == 0 || tl.Frames() == 0 {
		return errors.New("compile needs a video track with clips")
	}
	if w.From < 0 || w.From >= w.To || w.To > tl.Frames() {
		return fmt.Errorf("frames %d-%d are not inside the picture of %d frames", w.From, w.To, tl.Frames())
	}
	return nil
}

// piece is the part of one clip that falls inside a window, or a gap between clips.
type piece struct {
	clip *project.PlacedClip // nil for a gap
	// from and to are timeline frames; to is not included.
	from, to int
}

// pieces cuts a track to the window. The result has no gap after the last clip.
func pieces(t *project.PlacedTrack, w Window) []piece {
	var out []piece
	at := w.From
	for _, c := range t.Clips {
		from, to := max(w.From, c.Start), min(w.To, c.End())
		if from >= to {
			continue
		}
		if from > at {
			out = append(out, piece{from: at, to: from})
		}
		out = append(out, piece{clip: c, from: from, to: to})
		at = to
	}
	return out
}

// graph collects the filter chains and the inputs they read.
type graph struct {
	strings.Builder
	tl     *project.Timeline
	inputs []*project.PlacedClip
}

func (g *graph) chain(format string, args ...any) {
	if g.Len() > 0 {
		g.WriteString(";\n")
	}
	fmt.Fprintf(g, format, args...)
}

// input returns the index of the clip's ffmpeg input. Each clip has its own input, shared by its picture and sound.
func (g *graph) input(c *project.PlacedClip) int {
	for i, have := range g.inputs {
		if have == c {
			return i
		}
	}
	g.inputs = append(g.inputs, c)
	return len(g.inputs) - 1
}

// inputArgs opens the inputs without -ss, so each source is decoded from its first frame.
func (g *graph) inputArgs() []string {
	args := []string{"-hide_banner", "-nostdin", "-y"}
	for _, c := range g.inputs {
		if c.Kind == project.ClipImage {
			args = append(args, "-loop", "1", "-framerate", strconv.Itoa(g.tl.FPS))
		}
		args = append(args, "-i", FileArg(c.File))
	}
	return args
}

// picture builds one stream per video track and lays them over the first in file order.
func (g *graph) picture(w Window, label string) {
	var layers []string
	for i, t := range g.tl.Tracks {
		if t.Kind != project.KindVideo {
			continue
		}
		ps := pieces(t, w)
		base := i == 0
		// The first track is the whole background; later tracks may end early and leave it showing.
		if base {
			at := w.From
			if len(ps) > 0 {
				at = ps[len(ps)-1].to
			}
			if at < w.To {
				ps = append(ps, piece{from: at, to: w.To})
			}
		}
		if len(ps) == 0 {
			continue
		}
		var pads strings.Builder
		for k, p := range ps {
			g.videoPiece(p, base, fmt.Sprintf("v%d_%d", i, k))
			fmt.Fprintf(&pads, "[v%d_%d]", i, k)
		}
		layer := fmt.Sprintf("t%dv", i)
		g.chain("%sconcat=n=%d:v=1:a=0[%s]", pads.String(), len(ps), layer)
		layers = append(layers, layer)
	}
	under := layers[0]
	for i, over := range layers[1:] {
		next := fmt.Sprintf("s%d", i)
		g.chain("[%s][%s]overlay=eof_action=pass:format=auto[%s]", under, over, next)
		under = next
	}
	g.chain("[%s]format=yuv420p[%s]", under, label)
}

// videoPiece gives the piece's frames at the output size and rate. Bars and gaps are black on the first track and
// transparent on later ones.
func (g *graph) videoPiece(p piece, base bool, label string) {
	tl := g.tl
	frames := p.to - p.from
	format, bars := "yuv420p", "black"
	if !base {
		format, bars = "yuva420p", "black@0"
	}
	if p.clip == nil || p.clip.Kind == project.ClipColor {
		color := bars
		if p.clip != nil {
			color = "0x" + strings.TrimPrefix(p.clip.Color, "#")
		}
		g.chain("color=c=%s:s=%dx%d:r=%d,format=%s,trim=end_frame=%d,setpts=PTS-STARTPTS,setsar=1[%s]",
			color, tl.Width, tl.Height, tl.FPS, format, frames, label)
		return
	}

	c := p.clip
	var head string
	if c.Kind == project.ClipImage {
		head = fmt.Sprintf("trim=end_frame=%d,setpts=PTS-STARTPTS,", frames)
		// An image's transparent parts show black on the first track.
		if base {
			head += "format=rgba,premultiply=inplace=1,"
		} else {
			head += "format=rgba,"
		}
	} else {
		in := c.In + p.from - c.Start
		// The first setpts puts the first picture frame at zero before fps rounds timestamps to the output grid.
		head = fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d,trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,", tl.FPS, in, in+frames)
		if !base {
			head += "format=yuva420p,"
		}
	}
	g.chain("[%d:v:0]%sscale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2:reset_sar=1,"+
		"pad=%d:%d:-1:-1:%s,setsar=1,format=%s[%s]",
		g.input(c), head, tl.Width, tl.Height, tl.Width, tl.Height, bars, format, label)
}

// sound builds one stream per track that has sound in the window and mixes them at their own levels. The mix has
// exactly the samples of the window's frames.
func (g *graph) sound(w Window, label string) {
	at := func(frame int) int64 { return SampleAt(frame, g.tl.FPS, g.tl.AudioRate) }
	var mix strings.Builder
	tracks := 0
	for i, t := range g.tl.Tracks {
		ps := pieces(t, w)
		// A track's sound ends at its last audible piece.
		for len(ps) > 0 && !audible(ps[len(ps)-1]) {
			ps = ps[:len(ps)-1]
		}
		if len(ps) == 0 {
			continue
		}
		var pads strings.Builder
		for k, p := range ps {
			g.audioPiece(p, fmt.Sprintf("a%d_%d", i, k))
			fmt.Fprintf(&pads, "[a%d_%d]", i, k)
		}
		g.chain("%sconcat=n=%d:v=0:a=1[t%da]", pads.String(), len(ps), i)
		fmt.Fprintf(&mix, "[t%da]", i)
		tracks++
	}
	length := at(w.To) - at(w.From)
	switch tracks {
	case 0:
		g.chain("anullsrc=r=%d:cl=stereo,atrim=end_sample=%d,aformat=sample_fmts=fltp[%s]", g.tl.AudioRate, length, label)
		return
	case 1:
		g.chain("%s", mix.String())
	default:
		// Without normalize=0 amix divides every input by the number of inputs.
		g.chain("%samix=inputs=%d:normalize=0:duration=longest,", mix.String(), tracks)
	}
	fmt.Fprintf(g, "apad=whole_len=%d,atrim=end_sample=%d[%s]", length, length, label)
}

func audible(p piece) bool { return p.clip != nil && p.clip.Audio }

// audioPiece gives the piece's sound, or silence, with exactly the samples of its timeline frames.
func (g *graph) audioPiece(p piece, label string) {
	tl := g.tl
	at := func(frame int) int64 { return SampleAt(frame, tl.FPS, tl.AudioRate) }
	length := at(p.to) - at(p.from)
	if !audible(p) {
		g.chain("anullsrc=r=%d:cl=stereo,atrim=end_sample=%d,aformat=sample_fmts=fltp[%s]", tl.AudioRate, length, label)
		return
	}
	c := p.clip
	// Source frames are counted from the first video frame, so source sample 0 is the sample at that frame's time.
	// aresample pads or trims the sound to start there.
	var firstPTS int64
	if c.Info != nil && c.Info.Video != nil {
		firstPTS = int64(math.Round((c.Info.Video.StartTime - c.Info.StartTime) * float64(tl.AudioRate)))
	}
	// A piece that starts inside its clip takes the same samples there as a render of the whole timeline.
	start := at(c.In) + at(p.from) - at(c.Start)
	g.chain("[%d:a:0]aresample=%d:async=1:first_pts=%d,aformat=sample_fmts=fltp:channel_layouts=stereo,", g.input(c), tl.AudioRate, firstPTS)
	// apad comes before atrim: it fills the sound out to the clip's end when the source sound stops early, so the
	// trim has samples even when the clip starts after the sound has stopped.
	fmt.Fprintf(g, "apad=whole_len=%d,atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS", start+length, start, start+length)
	if c.Volume != 0 {
		fmt.Fprintf(g, ",volume=%gdB", c.Volume)
	}
	fmt.Fprintf(g, "[%s]", label)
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
