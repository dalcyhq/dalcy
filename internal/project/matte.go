package project

import (
	"errors"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

// The rules that read a matte file. `dalcy guide` prints them from these constants.
const (
	// MaxMatteBytes is the largest matte file.
	MaxMatteBytes = 1 << 30
	// MaxMatteFrames is the longest clip, in frames, that takes a matte. The render decodes the matte from its first
	// frame up to the clip's last, so the clip's length sets the work.
	MaxMatteFrames = 100000
	// MaxMattePixels is the most pixels in one frame of a matte file.
	MaxMattePixels = 3840 * 2160
	// MatteAspect is how far, as a fraction, the matte file's width over height may be from the clip's own.
	MatteAspect = 0.01
)

// Matte is a matte file: a video whose luma is the matte of a mask, from the first frame of the clip or layer, white where
// the mask shows the picture. With Source it belongs to the frames of the clip's media file instead, and plays as the clip
// plays them. It is scaled to the clip's fitted picture.
type Matte struct {
	// File is the matte file, relative to the project's directory unless absolute.
	File string
	// Range is the range the file's luma is coded in, "tv" (16 to 235) or "pc" (0 to 255), which the render expands.
	Range string
	// Packed is set for a file that is not YUV or gray, such as RGB, whose luma is worked out, not read from a plane.
	Packed bool `json:",omitempty"`
	// Retime plays a layer's matte at a constant speed, as the clip under the layer plays its source, or is nil. From is
	// then the source frame of the clip, counted from its In, that frame 0 of the file belongs to. For a clip's matte with
	// a Source, Retime is the clip's own.
	Retime *Retime `json:",omitempty"`
	From   int     `json:",omitempty"`
	// Source places the matte on the clip's media file, or is nil for a matte that starts with the clip. In is then the
	// clip's first source frame.
	Source *MatteSource `json:",omitempty"`
	In     int          `json:",omitempty"`
}

// MatteSource gives each frame of a matte its time in the clip's media file, in the file's own time base, so that `fps`
// keeps and drops the frames of both alike. Frame N has the timestamp round((N+First)*Mul/Div + Offset), in ticks of
// TickNum/TickDen seconds.
type MatteSource struct {
	// First is the frame of the media file, at its own rate, that frame 0 of the matte is. It is 0, and Offset gives the
	// place, when the two files differ in rate or the media file has no constant one.
	First            int
	Mul, Div         int64
	Offset           float64
	TickNum, TickDen int64
	// frames is how many frames the matte has at its own rate, and last the media file's last frame, or -1 when the frames
	// are not counted in the media file's own.
	frames, last int
}

// matteSource places a matte whose frame 0 is at seconds in the media file.
func matteSource(media, matte *ffmpeg.VideoStream, seconds float64) *MatteSource {
	s := &MatteSource{TickNum: media.TickNum, TickDen: media.TickDen}
	if s.TickNum <= 0 || s.TickDen <= 0 {
		s.TickNum, s.TickDen = 1, 1000000
	}
	rate := media
	if matte.RateNum > 0 && matte.RateDen > 0 && (!media.ConstantRate || media.RateNum <= 0 || media.RateDen <= 0 ||
		math.Abs(media.FrameRate()/matte.FrameRate()-1) > 1e-4) {
		rate = matte
	}
	s.Mul, s.Div = int64(rate.RateDen)*s.TickDen, int64(rate.RateNum)*s.TickNum
	s.frames, s.last = nativeFrames(matte), -1
	if rate == media {
		s.last = nativeFrames(media) - 1
		s.First = int(math.Round(seconds * media.FrameRate())) // the nearest frame, as a start can lie between two
	} else {
		s.Offset = seconds * float64(s.TickDen) / float64(s.TickNum)
	}
	return s
}

// nativeFrames is how many frames v has at its own rate, or 0 when that is not known.
func nativeFrames(v *ffmpeg.VideoStream) int {
	if v.Frames > 0 {
		return v.Frames
	}
	return int(math.Round(v.Seconds() * v.FrameRate()))
}

// shown is the frame, on the grid that First counts on, that frame n of the program's rate shows. It follows the `fps`
// filter: each frame goes to the program frame nearest to its timestamp, and a program frame shows the last one that has
// come by then.
func (s *MatteSource) shown(n, fps int) int {
	slot := func(k int) int {
		ts := math.Round(float64(k)*float64(s.Mul)/float64(s.Div) + s.Offset)
		return int(math.Floor(ts*float64(s.TickNum)*float64(fps)/float64(s.TickDen) + 0.5))
	}
	seconds := (float64(n)+0.5)/float64(fps) - s.Offset*float64(s.TickNum)/float64(s.TickDen)
	k := int(math.Floor(seconds*float64(s.Div)*float64(s.TickDen)/float64(s.Mul)/float64(s.TickNum))) + 2
	for slot(k) > n {
		k--
	}
	if s.last >= 0 {
		k = min(k, s.last) // the picture holds its last frame
	}
	return k
}

// seconds is the time in the media file at which frame k of that grid starts.
func (s *MatteSource) seconds(k int) string {
	at := (float64(k)*float64(s.Mul)/float64(s.Div) + s.Offset) * float64(s.TickNum) / float64(s.TickDen)
	return strconv.FormatFloat(math.Round(max(at, 0)*1e6)/1e6, 'f', -1, 64) + "s"
}

// ClipFrame is the clip frame at which a layer with a retimed matte starts: the first one that shows source frame From
// or a later one.
func (m *Matte) ClipFrame() int {
	if m.From == 0 { // a speed ramp has no P, and only a clip's matte, whose From is 0, has one
		return 0
	}
	return (m.From*m.Retime.Q + m.Retime.P - 1) / m.Retime.P
}

// matte reads `matte: {file, source}` of a clip mask, or `matte: {file, speed, from}` of a layer mask, for which pc is nil. The
// file is checked against the limits above, its size, shape and frame count against the picture and range, and added to
// the timeline's Files.
func (r *resolver) matte(tl *Timeline, p fieldPath, raw any, pc *PlacedClip, length int) (*Matte, bool) {
	fields, _ := raw.(map[string]any)
	set := "matte"
	if pc == nil {
		set = "layer.matte"
	}
	if !r.onlyFields(p, fields, fieldSets[set]...) {
		return nil, false
	}
	m := &Matte{}
	need := length // the frames of the file that the range shows
	if v, set := fields["speed"]; set {
		n, ok := number(v)
		if !ok || !speedInRange(n) {
			r.d.errorf(CodeInvalid, p.child("speed"), "write %s, the constant speed of the clip under the layer", speedWant)
			return nil, false
		}
		m.Retime = constantSpeed(math.Round(n*speedUnit), length)
	}
	if v, set := fields["from"]; set {
		text, _ := v.(string)
		if fields["speed"] == nil {
			r.d.errorf(CodeInvalid, p.child("from"), "from goes with `speed`; without one the matte starts with the layer")
			return nil, false
		}
		at, ok := r.frame(tl, p.child("from"), text, true)
		if !ok {
			return nil, false
		}
		if at > math.MaxInt32 {
			r.d.errorf(CodeRange, p.child("from"), "from %s is past the end of any clip", text)
			return nil, false
		}
		m.From = at
	}
	start, end := 0.0, 0 // with source, the seconds in the clip's file of the matte's frame 0, and the clip's end there in frames
	if v, set := fields["source"]; set {
		text, _ := v.(string)
		switch {
		case pc.Kind != ClipMedia:
			r.d.errorf(CodeInvalid, p.child("source"), "source is a time in a media file; a matte of an image or a color clip starts with the clip")
			return nil, false
		case pc.Smooth:
			r.d.errorf(CodeInvalid, p.child("source"), "the pictures that `smooth` adds lie between two source frames, so no matte frame belongs to "+
				"them; leave `source` out and make the matte from a render of the clip")
			return nil, false
		}
		t, at, ok := r.time(tl, p.child("source"), text, true)
		if !ok {
			return nil, false
		}
		start, _ = t.Seconds(tl.FPS)
		m.Source, m.In, m.Retime = &MatteSource{}, pc.In, pc.Retime
		need = pc.Out - pc.In
		if rt := pc.Retime; rt != nil {
			_, need = rt.SourceFrames(0, length)
		}
		end = pc.In + need
		need = end - at
	} else if m.Retime == nil {
		m.From = 0
	} else {
		start := m.ClipFrame()
		_, last := m.Retime.SourceFrames(start, start+length)
		need = last - m.From
	}
	file, _ := fields["file"].(string)
	switch {
	case file == "":
		r.d.errorf(CodeRequired, p.child("file"), "matte takes a `file`, a video of the matte")
		return nil, false
	case max(length, need) > MaxMatteFrames:
		r.d.errorf(CodeRange, p, "a masked range of %d frames is too long for the matte %s; the most is %d frames", max(length, need), file, MaxMatteFrames)
		return nil, false
	}
	input := r.cleanedInput(file)
	path := r.opened(input, r.abs(input))
	st, err := os.Stat(path)
	switch {
	case err != nil || !st.Mode().IsRegular():
		r.d.errorf(CodeMediaFile, p.child("file"), "matte file %s is not a readable file", file)
		return nil, false
	case st.Size() == 0:
		r.d.errorf(CodeInvalid, p.child("file"), "matte file %s is empty", file)
		return nil, false
	case st.Size() > MaxMatteBytes:
		r.d.errorf(CodeInvalid, p.child("file"), "matte file %s is %d bytes; the most is %d", file, st.Size(), MaxMatteBytes)
		return nil, false
	}
	info, err := r.prober.Probe(r.ctx, path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		r.d.errorf(CodeMediaFile, p.child("file"), "matte file %s does not exist", file)
		return nil, false
	case err != nil:
		r.d.errorf(CodeMediaFile, p.child("file"), "cannot read matte file %s: %s", file, err)
		return nil, false
	case info == nil || info.Video == nil || info.Video.Width <= 0 || info.Video.Height <= 0:
		r.d.errorf(CodeMediaFile, p.child("file"), "matte file %s has no picture; a matte is a video", file)
		return nil, false
	}
	v := info.Video
	// The clip's fitted picture has the aspect of the clip's source, or of the output for a color clip.
	cw, ch := tl.Width, tl.Height
	if pc != nil && pc.Info != nil && pc.Info.Video != nil {
		cw, ch = pc.Info.Video.DisplaySize()
	}
	mine, want := float64(v.Width)/float64(v.Height), float64(cw)/float64(ch)
	switch {
	case v.Width*v.Height > MaxMattePixels:
		r.d.errorf(CodeRange, p.child("file"), "matte file %s is %dx%d; the most is %d pixels a frame", file, v.Width, v.Height, MaxMattePixels)
		return nil, false
	case math.Abs(mine/want-1) > MatteAspect:
		r.d.errorf(CodeRange, p.child("file"), "matte file %s is %dx%d, which is not the shape of the clip's %dx%d picture; the matte is scaled to the fitted picture, so make it from a render of the clip",
			file, v.Width, v.Height, cw, ch)
		return nil, false
	}
	rng, packed, frames, why := matteFormat(v, tl.FPS)
	var from, to int // the source frames that the clip shows
	if m.Source != nil && why == "" {
		m.Source = matteSource(pc.Info.Video, v, start)
		from, to = m.Source.shown(pc.In, tl.FPS), m.Source.shown(end-1, tl.FPS)+1
	}
	switch {
	case why != "":
		r.d.errorf(CodeMediaFile, p.child("file"), "matte file %s %s", file, why)
		return nil, false
	case m.Source != nil && (from < m.Source.First || to > m.Source.First+m.Source.frames):
		s := m.Source
		r.d.errorf(CodeRange, p.child("file"), "matte file %s covers %s to %s of %s, and the clip shows the source frames of %s to %s; "+
			"take `in` and `out` within the matte, or make a matte of the range %s to %s and set `source` to its start",
			file, s.seconds(s.First), s.seconds(s.First+s.frames), pc.Media, s.seconds(from), s.seconds(to), s.seconds(from), s.seconds(to))
		return nil, false
	case m.Source == nil && frames < need:
		if pc != nil {
			r.d.errorf(CodeRange, p.child("file"), "matte file %s has %d frames at %d fps; the clip needs %d",
				file, frames, tl.FPS, need)
		} else {
			r.d.errorf(CodeRange, p.child("file"), "matte file %s has %d frames at %d fps; the layer range needs %d, counted from its first frame",
				file, frames, tl.FPS, need)
		}
		return nil, false
	}
	m.File, m.Range, m.Packed = input, rng, packed
	return m, true
}

// matteFormat is the one place that decides how the render reads a matte file's video, from what ffprobe says of it, so
// that the checks at load and the filter the compiler writes cannot disagree: the range its luma is coded in ("tv" or "pc",
// as the file says, else by its pixel format), whether its luma is a plane (YUV and gray) or worked out (RGB), and how
// many frames the render's `fps` filter makes of it at the project's rate. A file whose frame count at that rate cannot be
// known without decoding it, one of variable frame rate, is refused, and why says so.
func matteFormat(v *ffmpeg.VideoStream, fps int) (rng string, packed bool, frames int, why string) {
	family := func(prefixes ...string) bool {
		return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(v.PixFmt, p) })
	}
	packed = !family("yuv", "gray", "ya")
	switch {
	case v.ColorRange == "pc" || v.ColorRange == "tv":
		rng = v.ColorRange
	case packed || family("yuvj", "gray"):
		rng = "pc"
	default:
		rng = "tv"
	}
	if packed {
		rng = "pc"
	}
	if !v.ConstantRate {
		return rng, packed, 0, "has a variable frame rate, so the number of frames the render makes of it is not known; convert it to a constant frame rate"
	}
	return rng, packed, v.FramesAt(fps), ""
}
