// Package compile turns a resolved timeline into an FFmpeg filter graph and argument vector.
package compile

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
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
	// Notes say, for each video clip the run reads, where its picture input starts and why it is decoded from the start
	// when it is.
	Notes []string
	// Files are the project's files that the run opens, as inputs or from filters. project.FilePath gives their paths.
	Files []string
}

// EncoderThreads is the number of threads the video encoder uses. x264 otherwise starts about one and a half per
// core, each holding frames, so memory grows with the machine.
const EncoderThreads = 8

// DraftHeight is the picture height of a draft render.
const DraftHeight = project.DraftHeight

// Options selects what Build renders. The zero value is the whole timeline as the project describes it.
type Options struct {
	// Window is the part of the timeline to render. The zero value is all of it, with any sound after the picture.
	Window Window
	// Draft scales the finished picture down to DraftHeight lines and encodes with the fastest preset.
	Draft bool
	// Output replaces the project's output file when not empty.
	Output string
	// MeasureLoudness builds the first of the two loudness passes: the sound of the whole timeline through loudnorm in
	// measuring mode, to nowhere.
	MeasureLoudness bool
	// Loudness is what that pass measured. A full render of a project with output.loudness uses it to normalize.
	Loudness *Loudness
	// Part renders only the picture or only the sound, for joining parts rendered apart. The zero value is both.
	Part Part
	// Tags, when not empty, are setparams options that set the colour tags of every picture frame, so that parts
	// rendered apart carry the tags of the first part.
	Tags string
}

// Part is the streams a render writes.
type Part int

const (
	PartAll Part = iota
	// PartPicture writes the Window's picture alone.
	PartPicture
	// PartSound writes the sound of the whole timeline alone and ignores Window.
	PartSound
)

// Window is a range of timeline frames; To is not included.
type Window struct{ From, To int }

// Build compiles tl into a Plan whose graph is read from graphFile. tl must not be nil and must come from
// project.Load without errors.
func Build(tl *project.Timeline, graphFile string, o Options) (*Plan, error) {
	if o.Part == PartSound {
		// The sound of the whole timeline, whatever window the caller set.
		o.Window = Window{}
	}
	w := o.Window
	sound := w
	if w == (Window{}) {
		w.To, sound.To = tl.Frames(), tl.SoundFrames()
	}
	if err := checkWindow(tl, w); err != nil {
		return nil, err
	}

	g := &graph{tl: tl}
	if o.MeasureLoudness {
		g.programSound(Window{To: tl.SoundFrames()}, "mixa")
		g.chain("[mixa]%s[outa]", LoudnessFilter(tl, nil))
		args := append(g.inputArgs(), "-/filter_complex", graphFile, "-map", "[outa]", "-f", "null", "-")
		return &Plan{Graph: g.String(), Args: args, Files: g.files}, nil
	}
	picture := "outv"
	videoCodec := tl.Output.VideoCodec
	audioCodec := tl.Output.AudioCodec
	audioRate := tl.AudioRate
	draftCRF := tl.Output.CRF
	if o.Draft {
		videoCodec = project.DefaultVideoCodec
		audioCodec = project.DefaultAudioCodec
		audioRate = 48000
		draftCRF = vcDefaultCRF(videoCodec)
		if tl.Output.VideoCodec == "h264" || tl.Output.VideoCodec == "h265" {
			draftCRF = min(tl.Output.CRF, 51)
		}
	}
	vc, _ := project.LookupVideo(videoCodec)
	ac, _ := project.LookupAudio(audioCodec)
	preset := tl.Output.Preset
	if err := EditSizeRefusal(tl, o.Draft); err != nil {
		return nil, err
	}
	if o.Draft {
		preset = vc.DraftPreset
		if tl.Height > DraftHeight {
			picture = "fullv"
		}
	}
	if o.Part != PartSound {
		if o.Tags == "" {
			g.programPicture(w, picture)
		} else {
			g.programPicture(w, "tagv")
			g.chain("[tagv]setparams=%s[%s]", o.Tags, picture)
		}
		// The picture is composed at the output size and only then scaled down.
		if picture != "outv" {
			g.chain("[%s]scale=-2:%d[outv]", picture, DraftHeight)
		}
	}
	if o.Part != PartPicture {
		var finish []string
		if o.Loudness != nil && tl.Output.Loudness != nil && o.Window == (Window{}) && !o.Draft {
			finish = append(finish, LoudnessFilter(tl, o.Loudness))
		}
		if tl.Output.Limiter {
			finish = append(finish, LimiterFilter(tl))
		}
		if len(finish) > 0 {
			g.programSound(sound, "mixa")
			g.chain("[mixa]%s[outa]", strings.Join(finish, ","))
		} else {
			g.programSound(sound, "outa")
		}
	}

	output := o.Output
	if output == "" {
		output = tl.Output.File
	}
	out := FileArg(output)
	args := append(g.inputArgs(), "-/filter_complex", graphFile)
	if o.Part != PartSound {
		args = append(args, "-map", "[outv]")
	}
	if o.Part != PartPicture {
		args = append(args, "-map", "[outa]")
	}
	if o.Part != PartSound {
		encoder, pixFmt := encoderArgs(tl, vc, preset, o.Draft, draftCRF)
		args = append(args, encoder...)
		// The tag is for MP4 only; a part is MPEG-TS and the join sets the tag.
		if vc.MP4Tag != "" && o.Part == PartAll && strings.EqualFold(filepath.Ext(output), ".mp4") {
			args = append(args, "-tag:v", vc.MP4Tag)
		}
		args = append(args, "-pix_fmt", pixFmt, "-r", strconv.Itoa(tl.FPS))
		if vc.Threads && (o.Draft || tl.Output.Hardware == "") {
			args = append(args, "-threads:v", strconv.Itoa(EncoderThreads))
		}
	}
	if o.Part != PartPicture {
		// The loader refused a rate the codec does not take, so this does not fail here.
		af, err := ac.Output(audioRate)
		if err != nil {
			return nil, err
		}
		args = append(args, "-c:a", ac.Encoder)
		if !ac.Lossless() {
			bitrate := tl.Output.AudioBitrate
			if o.Draft {
				bitrate = ac.DefaultBitrate
			}
			args = append(args, "-b:a", bitrate)
		}
		args = append(args, "-ar", strconv.Itoa(af.Rate))
	}
	// A draft always uses MP4. Full renders keep the project's container behavior.
	container := tl.Output.Container
	if o.Draft {
		container = "mp4"
	}
	if c, known := project.LookupContainer(container); o.Part == PartAll && (!known || c.FastStart) {
		args = append(args, "-movflags", "+faststart")
	}
	if o.Draft && o.Part == PartAll {
		args = append(args, "-f", "mp4")
	}
	args = append(args, "-progress", "pipe:1", "-nostats", out)
	frames := w.To - w.From
	if o.Part == PartSound {
		frames = 0 // the sound has no picture frames; it runs to the end of the sound
	}
	return &Plan{Graph: g.String(), Args: args, Output: out, Frames: frames, Notes: g.notes, Files: g.files}, nil
}

// DraftPreset returns the fastest preset of the software H.264 draft encoder.
func DraftPreset(_ *project.Timeline) string {
	vc, _ := project.LookupVideo(project.DefaultVideoCodec)
	return vc.DraftPreset
}

// encoderArgs returns the encoder, preset and quality options for the project's video codec, and the pixel format
// to write. Hardware, software and edit codecs all come from here, so a render and `check` read one table. An edit
// codec's quality is its profile, and its pixel format is always passed: ffmpeg would otherwise pick its own.

func vcDefaultCRF(codec string) int {
	vc, _ := project.LookupVideo(codec)
	return vc.DefaultCRF
}

func encoderArgs(tl *project.Timeline, vc *project.VideoCodec, preset string, draft bool, draftCRF int) ([]string, string) {
	if draft {
		return []string{"-c:v", vc.Encoder, vc.PresetFlag, preset, "-crf", strconv.Itoa(draftCRF)}, "yuv420p"
	}
	if p, ok := vc.LookupProfile(tl.Output.Profile); ok && len(vc.Profiles) > 0 {
		return append([]string{"-c:v", vc.Encoder}, p.Args...), p.PixFmt
	}
	cq := strconv.Itoa(tl.Output.CRF)
	if hw := vc.NVENC; tl.Output.Hardware != "" {
		return append([]string{"-c:v", hw.Encoder, "-preset", preset, "-cq", cq}, hw.Extra...), "yuv420p"
	}
	return append([]string{"-c:v", vc.Encoder, vc.PresetFlag, preset, "-crf", cq}, vc.Extra...), "yuv420p"
}

// Picture returns a plan with only the ffmpeg input arguments, the files and the filter chains that produce the window's frames, at the output
// size and rate, on the pad named label. It is the picture part of Build, for stills and sheets. The zero Window is
// the whole picture.
func Picture(tl *project.Timeline, w Window, label string) (*Plan, error) {
	if w == (Window{}) {
		w.To = tl.Frames()
	}
	if err := checkWindow(tl, w); err != nil {
		return nil, err
	}
	g := &graph{tl: tl}
	g.programPicture(w, label)
	args := g.inputArgs()
	return &Plan{Graph: g.String(), Args: args, Files: g.files}, nil
}

func checkWindow(tl *project.Timeline, w Window) error {
	if len(tl.Tracks) == 0 || tl.Frames() == 0 {
		return errors.New("compile needs a video track with clips")
	}
	if w.From < 0 || w.From >= w.To || w.To > tl.Frames() {
		return fmt.Errorf("frames %d-%d are not inside the picture of %d frames", w.From, w.To, tl.Frames())
	}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if c.Stabilize != nil && c.Analysis == nil {
				return fmt.Errorf("clip %s is stabilized but has no analysis", c.Name())
			}
			if !c.Smooth {
				continue
			}
			// The render asks the rules the check asked, so it never builds a graph the interpolator refuses.
			if why := project.SmoothRefusal(c); why != "" {
				return fmt.Errorf("clip %s: smooth %s", c.Name(), why)
			}
		}
	}
	return nil
}

// piece is the part of one clip that a window needs, or a gap between clips.
type piece struct {
	clip *project.PlacedClip // nil for a gap
	// from and to are timeline frames; to is not included.
	from, to int
	// blends is set for a clip that takes part in a transition anywhere on its track, whether or not the window
	// shows the blend.
	blends bool
}

// run is a piece, or several clips blended one into the next.
type run struct {
	pieces []piece
	// from and to are the part of the run inside the window.
	from, to int
}

// runs cuts a track to the window. A blend is built from its first frame, so the pieces of a run may reach outside
// the window; the run is trimmed afterwards. The result has no gap after the last clip.
func runs(t *project.PlacedTrack, w Window) []run {
	// A clip blends when it has a transition or the next clip on the track has one into it.
	blending := map[*project.PlacedClip]struct{}{}
	for i, c := range t.Clips {
		if c.Transition != "" {
			blending[c] = struct{}{}
			blending[t.Clips[i-1]] = struct{}{}
		}
	}
	var clips []*project.PlacedClip
	for _, c := range t.Clips {
		if c.Start < w.To && c.End() > w.From {
			clips = append(clips, c)
		}
	}
	// blends reports whether clips[i] blends into the one before it.
	blends := func(i int) bool { return i > 0 && i < len(clips) && clips[i].Start < clips[i-1].End() }

	var out []run
	at := w.From
	for i, c := range clips {
		_, mixes := blending[c]
		p := piece{clip: c, from: max(w.From, c.Start), to: min(w.To, c.End()), blends: mixes}
		if blends(i) {
			p.from, p.to = c.Start, max(p.to, clips[i-1].End())
		}
		if blends(i + 1) {
			p.from, p.to = min(p.from, clips[i+1].Start), c.End()
		}
		if !blends(i) {
			if p.from > at {
				out = append(out, run{pieces: []piece{{from: at, to: p.from}}, from: at, to: p.from})
			}
			out = append(out, run{from: max(w.From, p.from)})
		}
		r := &out[len(out)-1]
		r.pieces = append(r.pieces, p)
		r.to = min(w.To, p.to)
		at = r.to
	}
	return out
}

// graph collects the filter chains and the inputs they read.
type graph struct {
	strings.Builder
	tl     *project.Timeline
	inputs []input
	notes  []string
	files  []string
	// force makes pictureInput seek or not whatever the clip says, for the seek check.
	force int
}

const (
	forceNone = iota
	forceSeek
	forceFull
)

// input is one ffmpeg input: a clip's file, opened at seek when that is not nil, or a matte file.
type input struct {
	clip *project.PlacedClip
	seek *seek
	// matte is a matte file, which no clip owns; it is read from its first frame, once for each use.
	matte string
}

// read adds a project's file to those the run opens and returns its name. Every name of one that goes into the graph or
// the arguments passes through here.
func (g *graph) read(file string) string {
	if !slices.Contains(g.files, file) {
		g.files = append(g.files, file)
	}
	return file
}

func (g *graph) chain(format string, args ...any) {
	if g.Len() > 0 {
		g.WriteString(";\n")
	}
	fmt.Fprintf(g, format, args...)
}

// input returns the index of the clip's ffmpeg input that is read from the start of the file: its sound, and any
// picture that is not seeked.
func (g *graph) input(c *project.PlacedClip) int { return g.open(c, nil) }

// pictureInput returns the index of the input that the clip's picture is read from, with the seek that was chosen
// for it, or nil when the picture is decoded from the first frame.
func (g *graph) pictureInput(c *project.PlacedClip) (int, *seek) {
	var s *seek
	var reason string
	switch g.force {
	case forceNone:
		s, reason = seekPoint(g.tl, c)
	case forceSeek:
		if frame, ss, why := SeekStart(g.tl, c); why == "" {
			s = &seek{frame, ss}
		}
	}
	if g.force == forceNone && c.Kind == project.ClipMedia && c.Info != nil && c.Info.Video != nil {
		note := seekNote(c, s, reason, g.tl.FPS)
		if !slices.Contains(g.notes, note) {
			g.notes = append(g.notes, note)
		}
	}
	return g.open(c, s), s
}

func (g *graph) open(c *project.PlacedClip, s *seek) int {
	for i, have := range g.inputs {
		if have.clip == c && (have.seek == nil) == (s == nil) {
			return i
		}
	}
	g.inputs = append(g.inputs, input{clip: c, seek: s})
	return len(g.inputs) - 1
}

// inputArgs opens the inputs, a seeked picture at its start and everything else from the first frame.
func (g *graph) inputArgs() []string {
	args := []string{"-hide_banner", "-nostdin", "-y"}
	for _, in := range g.inputs {
		if in.matte != "" {
			args = append(args, "-i", FileArg(g.read(in.matte)))
			continue
		}
		if in.clip.Kind == project.ClipImage {
			args = append(args, "-loop", "1", "-framerate", strconv.Itoa(g.tl.FPS))
		}
		if in.seek != nil {
			args = append(args, "-ss", strconv.FormatFloat(in.seek.ss, 'f', 6, 64))
		}
		args = append(args, "-i", FileArg(g.read(in.clip.File)))
	}
	return args
}

// picture builds one stream per video track and lays them over the first in file order.
func (g *graph) picture(w Window, label string) {
	var layers, modes []string
	for i, t := range g.tl.Tracks {
		if t.Kind != project.KindVideo {
			continue
		}
		rs := runs(t, w)
		base := i == 0
		// The first track is the whole background; later tracks may end early and leave it showing. A blended track
		// is mixed frame by frame with the picture below, so it runs to the end of the window, clear where it has no clip.
		if base || t.Blend != "" {
			at := w.From
			if len(rs) > 0 {
				at = rs[len(rs)-1].to
			}
			if at < w.To {
				rs = append(rs, run{pieces: []piece{{from: at, to: w.To}}, from: at, to: w.To})
			}
		}
		if len(rs) == 0 {
			continue
		}
		// concat gives all the runs of a track the format of the first one, and xfade yields 4:4:4. So in a whole render
		// of the first track the runs are 4:4:4 if a blend comes first, and else 4:2:0 with the blends converted once.
		// A window may start elsewhere, so it is given the format of the whole render, with or without a blend of
		// its own; the runs are converted explicitly, which is what FFmpeg does by itself.
		var pixfmt string
		if base && slices.ContainsFunc(t.Clips, func(c *project.PlacedClip) bool { return c.Transition != "" }) {
			pixfmt = "yuv420p"
			if first := runs(t, Window{To: g.tl.Frames()}); len(first) > 0 && len(first[0].pieces) > 1 {
				pixfmt = "yuv444p"
			}
		}
		var pads strings.Builder
		for k, r := range rs {
			fmt.Fprintf(&pads, "[%s]", g.videoRun(r, base, pixfmt, fmt.Sprintf("v%d_%d", i, k)))
		}
		layer := fmt.Sprintf("t%dv", i)
		// concat rounds its timestamps; overlay pairs frames by time, so every track is put back on one frame grid.
		g.chain("%sconcat=n=%d:v=1:a=0,settb=1/%d,setpts=N[%s]", pads.String(), len(rs), g.tl.FPS, layer)
		layers = append(layers, layer)
		modes = append(modes, t.Blend)
	}
	under := layers[0]
	for i, over := range layers[1:] {
		next := fmt.Sprintf("s%d", i)
		if mode := modes[i+1]; mode != "" {
			for _, c := range BlendChains(under, over, next, mode) {
				g.chain("%s", c)
			}
		} else {
			g.chain("[%s][%s]overlay=eof_action=pass:format=auto[%s]", under, over, next)
		}
		under = next
	}
	g.chain("[%s]format=yuv420p[%s]", under, label)
}

// videoRun builds the frames of a run inside the window and returns the pad that carries them. A pixfmt sets the
// format the run leaves in; it is empty when the track has no blend.
func (g *graph) videoRun(r run, base bool, pixfmt, label string) string {
	// Above the first track a blend must mix colour by how much of it is seen: the colour of a clear pixel would
	// otherwise tint it. So the sides are premultiplied by alpha, and the result divided by it again.
	premultiply, restore := "", ""
	if !base {
		premultiply, restore = "format=gbrap,premultiply=inplace=1,", "unpremultiply=inplace=1,format=yuva420p,"
	}
	fps := g.tl.FPS
	seconds := func(frames int) float64 { return float64(frames) / float64(fps) }
	first := r.pieces[0]
	if len(r.pieces) == 1 && first.blends {
		// In a render with the blend, xfade takes 4:4:4 pictures, so FFmpeg converts the clip's 4:2:0 frames to 4:4:4
		// and back, which changes their chroma, also for the frames outside the blend. A window without the blend
		// makes the same conversion, so its frames are those of the full render.
		g.videoPiece(first, base, label+"_p")
		pair := "format=yuv444p"
		if pixfmt != "yuv444p" {
			pair += ",format=yuv420p"
		}
		if !base {
			pair = strings.TrimSuffix(premultiply+restore, ",")
		}
		g.chain("[%s_p]%s[%s]", label, pair, label)
	} else if len(r.pieces) == 1 && pixfmt != "" {
		g.videoPiece(first, base, label+"_p")
		g.chain("[%s_p]format=%s[%s]", label, pixfmt, label)
	} else if len(r.pieces) == 1 {
		g.videoPiece(first, base, label)
	} else {
		under := ""
		for j, p := range r.pieces {
			g.videoPiece(p, base, fmt.Sprintf("%s_%d", label, j))
			// xfade needs both sides at the same constant rate and time base.
			next := fmt.Sprintf("%s_%dc", label, j)
			g.chain("[%s_%d]%sfps=%d,settb=1/%d[%s]", label, j, premultiply, fps, fps, next)
			if j == 0 {
				under = next
				continue
			}
			kind := project.TransitionXFade(p.clip.Transition)
			joined := fmt.Sprintf("%s_%dx", label, j)
			if p.clip.TransitionExpr != "" {
				// The text holds no quote, so single quotes keep its commas out of the filter graph syntax.
				kind += ":expr='" + project.WrapTransitionExpr(p.clip.TransitionExpr) + "'"
			}
			g.chain("[%s][%s]xfade=transition=%s:duration=%.6f:offset=%.6f[%s]",
				under, next, kind, seconds(p.clip.Overlap), seconds(p.clip.Start-first.from), joined)
			under = joined
		}
		format := ""
		if pixfmt != "" {
			format = ",format=" + pixfmt
		}
		g.chain("[%s]%strim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS%s[%s]",
			under, restore, r.from-first.from, r.to-first.from, format, label)
	}
	return label
}

// videoPiece gives the piece's frames at the output size and rate. Bars and gaps are black on the first track and
// transparent on later ones.
func (g *graph) videoPiece(p piece, base bool, label string) {
	if p.clip != nil && changesPicture(p.clip) {
		g.effectPiece(p, base, label)
		return
	}
	g.plainPiece(p, base, label)
}

func (g *graph) plainPiece(p piece, base bool, label string) {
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
		source := label
		if p.clip != nil && len(p.clip.Grades) > 0 {
			source = label + "_src"
		}
		g.chain("color=c=%s:s=%dx%d:r=%d,format=%s,trim=end_frame=%d,setpts=PTS-STARTPTS,setsar=1[%s]",
			color, tl.Width, tl.Height, tl.FPS, format, frames, source)
		if source != label {
			graded := g.grade(p.clip, source, label, p.from-p.clip.Start, frames, !base)
			g.chain("[%s]format=%s[%s]", graded, format, label)
		}
		return
	}

	if p.clip.Kind == project.ClipText {
		g.textPiece(p, base, label)
		return
	}

	c := p.clip
	var head string
	// The input is opened first, because a seek moves the frame numbers the chains below count from.
	var pic int
	var sk *seek
	if c.Kind == project.ClipMedia {
		pic, sk = g.pictureInput(c)
	}
	skip := 0
	if sk != nil {
		skip = sk.frame
	}
	// after is the filter text that follows the scale, ending in a comma when it is not empty.
	var after string
	if c.Kind == project.ClipImage {
		head = fmt.Sprintf("trim=end_frame=%d,setpts=PTS-STARTPTS,", frames)
		// An image's transparent parts show black on the first track. A graded one is flattened only after the grade,
		// which would otherwise color them.
		if base && len(c.Grades) == 0 {
			head += "format=rgba,premultiply=inplace=1,"
		} else {
			head += "format=rgba,"
		}
	} else {
		in := c.In - skip + p.from - c.Start
		// The first setpts puts the first picture frame at zero before fps rounds timestamps to the output grid.
		head = fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d,trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,", tl.FPS, in, in+frames)
		switch {
		case c.Smooth:
			head = SmoothHead(c, p.from-c.Start, p.to-c.Start, tl.FPS, skip)
			// The interpolator takes no alpha, so the formats below follow it.
			after = SmoothTail(c, p.from-c.Start, p.to-c.Start, tl.FPS) + ","
		case c.Retime != nil:
			head = retimeHead(c, p.from-c.Start, p.to-c.Start, tl.FPS, skip)
		}
		if !base && c.Key == nil {
			// A masked clip keeps the source's chroma resolution until the mask has read it. A keyed clip keeps the
			// source's format whole, chroma and coding, until the key has read it.
			form := "format=" + sourceFormat(c, true) + ","
			if !slices.ContainsFunc(c.Grades, func(gr project.Grade) bool { return gr.Mask != nil }) {
				form = "format=yuva420p,"
			}
			if c.Smooth {
				after += form
			} else {
				head += form
			}
		}
	}
	if c.Kind == project.ClipImage {
		pic = g.input(c)
	}
	fit := ffmpeg.FitFilter(tl.Width, tl.Height)
	if l := c.Level; l != nil {
		fit = fmt.Sprintf("rotate=%g*PI/180,crop=%d:%d:exact=1,scale=%d:%d,setsar=1",
			l.Rotate, l.W, l.H, tl.Width, tl.Height)
	}
	scale := fmt.Sprintf("[%d:v:0]%s%s", pic, head, fit)
	if after != "" {
		scale += "," + strings.TrimSuffix(after, ",")
	}
	if c.VideoDenoise != nil {
		// Denoise comes first: the grain would otherwise be moved by the stabilizing transform.
		scale = fmt.Sprintf("[%d:v:0]%s", pic, DenoisedFrames(tl, c, skip, p.from-c.Start, frames, true, c.Stabilize != nil))
	}
	if c.Stabilize != nil {
		// Stabilizing needs the clip's whole range, as analyzed, whatever part of it this piece shows.
		if c.VideoDenoise == nil {
			scale = fmt.Sprintf("[%d:v:0]%s", pic, stabSource(tl, c, skip))
		}
		scale += "," + stabilize(tl, c, p.from-c.Start, frames)
	}
	if c.Key != nil {
		scale += "," + KeyFilters(c.Key)
		if c.Key.Garbage != nil {
			scale += "," + g.matteAlpha(c.Key.Garbage, p.from-c.Start)
		}
	}
	place := fmt.Sprintf("pad=%d:%d:-1:-1:%s,setsar=1,format=%s[%s]", tl.Width, tl.Height, bars, format, label)
	// The shape mask comes after the grades, which then see an opaque picture, and before the bars, which stay as they are.
	var shape string
	if c.ShapeMask != nil && c.ShapeMask.Matte == nil {
		shape = g.matteAlpha(c.ShapeMask, p.from-c.Start) + ","
	}
	if len(c.Grades) == 0 {
		if c.ShapeMask != nil && c.ShapeMask.Matte != nil {
			g.chain("%s[%s_cut]", scale, label)
			g.chain("[%s]%s", g.matteCut(c.ShapeMask, label+"_cut", label+"_m", p.from-c.Start, frames), place)
			return
		}
		g.chain("%s,%s%s", scale, shape, place)
		return
	}
	// The picture is graded before the bars are added, so they stay as they are.
	g.chain("%s[%s_src]", scale, label)
	graded := g.grade(c, label+"_src", label, p.from-c.Start, frames, !base || c.Kind == project.ClipImage)
	if base && c.Kind == project.ClipImage {
		place = "format=rgba,premultiply=inplace=1," + place
	}
	if c.ShapeMask != nil && c.ShapeMask.Matte != nil {
		graded = g.matteCut(c.ShapeMask, graded, label+"_m", p.from-c.Start, frames)
	}
	g.chain("[%s]%s%s", graded, shape, place)
}

// sound builds one stream per track that has sound in the window and mixes them at their own levels. The mix has
// exactly the samples of the window's frames.
func (g *graph) sound(w Window, label string) {
	at := func(frame int) int64 { return SampleAt(frame, g.tl.FPS, g.tl.AudioRate) }
	streams := map[int]string{}
	var order []int
	for i, t := range g.tl.Tracks {
		rs := runs(t, w)
		// A track's sound ends at its last audible run.
		for len(rs) > 0 && !slices.ContainsFunc(rs[len(rs)-1].pieces, audible) {
			rs = rs[:len(rs)-1]
		}
		if len(rs) == 0 {
			continue
		}
		var pads strings.Builder
		for k, r := range rs {
			fmt.Fprintf(&pads, "[%s]", g.audioRun(r, fmt.Sprintf("a%d_%d", i, k)))
		}
		g.chain("%sconcat=n=%d:v=0:a=1[t%da]", pads.String(), len(rs), i)
		streams[i] = fmt.Sprintf("t%da", i)
		if t.Compress != nil {
			g.chain("[t%da]%s[t%dc]", i, CompressFilter(*t.Compress), i)
			streams[i] = fmt.Sprintf("t%dc", i)
		}
		order = append(order, i)
	}
	length := at(w.To) - at(w.From)
	g.duck(streams, length)
	var mix strings.Builder
	for _, i := range order {
		fmt.Fprintf(&mix, "[%s]", streams[i])
	}
	tracks := len(order)
	switch tracks {
	case 0:
		g.chain("anullsrc=r=%d:cl=%s,atrim=end_sample=%d,aformat=sample_fmts=fltp[%s]", g.tl.AudioRate, project.MixLayout, length, label)
		return
	case 1:
		g.chain("%s", mix.String())
	default:
		// Without normalize=0 amix divides every input by the number of inputs. amix sometimes leaves frames without
		// a timestamp once its first input has ended, and the muxer then gives each one the last timestamp plus one:
		// 2 of 5 renders of one project played 3.0 s of a 3.5 s mix. Every input starts at 0 and has no gaps, so the
		// sample count gives each frame its timestamp.
		g.chain("%samix=inputs=%d:normalize=0:duration=longest,asetpts=N/SR/TB,", mix.String(), tracks)
	}
	fmt.Fprintf(g, "apad=whole_len=%d,atrim=end_sample=%d[%s]", length, length, label)
}

// duck lowers each ducked track's stream under its key track's, and updates streams. The key stream is split so that
// it still goes to the mix. The key is first made into a steady signal that is full level whenever there is sound
// above -45 dB and silent otherwise, so that sidechaincompress at ratio 20 lowers the track by close to the amount
// whatever the level of the key: the threshold is where a full-level key is that many dB over it. sidechaincompress
// ends as soon as either input ends, dropping samples of the other that it has not paired yet, so both inputs are
// padded with silence and the result is trimmed to the window's length samples: the track then always plays out and
// recovers. With only the key padded, the track lost up to 0.16 s of its end in 3 of 40 renders run 4 at a time, when
// the key's branch fell behind.
func (g *graph) duck(streams map[int]string, length int64) {
	byKey := map[int][]int{}
	for i, t := range g.tl.Tracks {
		if _, ok := streams[i]; ok && t.Duck != nil {
			if _, ok := streams[t.Duck.Key]; ok {
				byKey[t.Duck.Key] = append(byKey[t.Duck.Key], i)
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(byKey)) {
		outs := fmt.Sprintf("[t%da_m]", key)
		for n := range byKey[key] {
			outs += fmt.Sprintf("[t%da_k%d]", key, n)
		}
		g.chain("[%s]asplit=%d%s", streams[key], len(byKey[key])+1, outs)
		streams[key] = fmt.Sprintf("t%da_m", key)
		for n, i := range byKey[key] {
			d := g.tl.Tracks[i].Duck
			threshold := math.Max(0.000976, math.Pow(10, -d.Amount/duckGain/20))
			g.chain("[t%da_k%d]compand=attacks=0.002:decays=0.05:points=-60/-115|-45/-115|-44/0|0/0:soft-knee=0.01,apad[t%da_key]",
				key, n, i)
			g.chain("[%s]apad[t%da_p]", streams[i], i)
			g.chain("[t%da_p][t%da_key]sidechaincompress=threshold=%g:ratio=20:attack=%g:release=%g:makeup=1,"+
				"atrim=end_sample=%d[t%da_d]", i, i, threshold, d.Attack, d.Release, length, i)
			streams[i] = fmt.Sprintf("t%da_d", i)
		}
	}
}

// duckGain is the fraction of the dB a full-level key is over the threshold that sidechaincompress takes off at
// ratio 20, less what the attack and the release leave: found by measuring a 440 Hz tone ducked by 6, 12 and 20 dB.
const duckGain = 0.89

func audible(p piece) bool { return p.clip != nil && p.clip.Audio }

// audioRun builds the sound of a run inside the window and returns the pad that carries it.
func (g *graph) audioRun(r run, label string) string {
	at := func(frame int) int64 { return SampleAt(frame, g.tl.FPS, g.tl.AudioRate) }
	first := r.pieces[0]
	if len(r.pieces) == 1 {
		g.audioPiece(first, label)
		return label
	}
	under := label + "_0"
	g.audioPiece(first, under)
	for j := 1; j < len(r.pieces); j++ {
		c := r.pieces[j].clip
		next, joined := fmt.Sprintf("%s_%d", label, j), fmt.Sprintf("%s_%dx", label, j)
		g.audioPiece(r.pieces[j], next)
		g.chain("[%s][%s]acrossfade=ns=%d[%s]", under, next, at(c.Start+c.Overlap)-at(c.Start), joined)
		under = joined
	}
	g.chain("[%s]atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS[%s]",
		under, at(r.from)-at(first.from), at(r.to)-at(first.from), label)
	return label
}

// volumeBlock is the most samples that share one level of a keyed volume.
const volumeBlock = 64

// audioPiece gives the piece's sound, or silence, with exactly the samples of its timeline frames.
func (g *graph) audioPiece(p piece, label string) {
	tl := g.tl
	at := func(frame int) int64 { return SampleAt(frame, tl.FPS, tl.AudioRate) }
	length := at(p.to) - at(p.from)
	if !audible(p) {
		g.chain("anullsrc=r=%d:cl=%s,atrim=end_sample=%d,aformat=sample_fmts=fltp[%s]", tl.AudioRate, project.MixLayout, length, label)
		return
	}
	c := p.clip
	// aresample pads or trims the sound to start at the clip's source time zero.
	firstPTS := int64(math.Round(c.SoundOffset * float64(tl.AudioRate)))
	// A piece that starts inside its clip takes the same samples there as a render of the whole timeline.
	base := at(c.In)
	start := base + at(p.from) - at(c.Start)
	g.chain("[%d:a:0]aresample=%d:async=1:first_pts=%d,aformat=sample_fmts=fltp:channel_layouts=%s,", g.input(c), tl.AudioRate, firstPTS, project.MixLayout)
	if c.SoundChanged() {
		// The clip's whole source range is played at its speed and pitch first, and what follows counts samples of the clip.
		total := at(c.End()) - at(c.Start)
		speed := 1.0
		if c.Retime != nil {
			speed = float64(c.Retime.P) / float64(c.Retime.Q)
		}
		if c.Retime != nil && c.Retime.P == 0 {
			g.rampSound(c, label, base)
			if c.Pitch != nil {
				fmt.Fprintf(g, "%s,", shiftSound(c.Pitch.Factor(), total))
			}
		} else {
			fmt.Fprintf(g, "%s,", PitchedSound(tl.AudioRate, speed, c.Pitch, base, at(c.Out), total))
		}
		base = 0
		start = at(p.from) - at(c.Start)
	}
	// apad comes before atrim: it fills the sound out to the clip's end when the source sound stops early, so the
	// trim has samples even when the clip starts after the sound has stopped.
	fmt.Fprintf(g, "apad=whole_len=%d,", start+length)
	// The equalizer and denoiser also work on the source's samples, before the trim, so that a piece cut from a clip
	// has the sound of the whole clip. They come before the fades and the volume.
	for _, b := range c.EQ {
		switch b.Type {
		case "peak":
			fmt.Fprintf(g, "equalizer=f=%g:t=q:w=%g:g=%g,", b.Freq, b.Q, b.Gain)
		default:
			fmt.Fprintf(g, "%s=f=%g,", b.Type, b.Freq)
		}
	}
	humFilter(g, c.Hum)
	denoiseFilter(g, c, tl.AudioRate, start+length)
	if c.Compress != nil {
		// acompressor keeps every sample in place and has no delay, so it needs no padding.
		fmt.Fprintf(g, "%s,", CompressFilter(*c.Compress))
	}
	// Fades are placed on the source's samples, before the trim, so a piece cut from a clip fades as the clip does.
	if c.FadeIn > 0 {
		fmt.Fprintf(g, "afade=t=in:ss=%d:ns=%d,", base, at(c.Start+c.FadeIn)-at(c.Start))
	}
	if c.FadeOut > 0 {
		n := at(c.End()) - at(c.End()-c.FadeOut)
		fmt.Fprintf(g, "afade=t=out:ss=%d:ns=%d,", base+at(c.End())-at(c.Start)-n, n)
	}
	cut := start
	if len(c.Volume) > 1 {
		// volume computes its level once for each block of samples, at the block's start. The blocks are counted from
		// the clip's first sample, so a piece cut from a clip gets the same levels as the whole clip, and none is longer
		// than a frame, so a level held for one frame is reached. The small addition keeps a start on its own frame.
		fmt.Fprintf(g, "atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS,asetnsamples=n=%d:p=0,"+
			"volume=eval=frame:volume='pow(10,(%s)/20)',",
			base, start+length, max(1, min(volumeBlock, tl.AudioRate/tl.FPS)),
			formula(c.Volume, fmt.Sprintf("(t*%d+0.000001)", tl.FPS)))
		cut = start - base
	}
	fmt.Fprintf(g, "atrim=start_sample=%d:end_sample=%d,asetpts=PTS-STARTPTS", cut, cut+length)
	if len(c.Volume) == 1 {
		fmt.Fprintf(g, ",volume=%gdB", c.Volume[0].Value)
	}
	panFilter(g, c, start-base)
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
