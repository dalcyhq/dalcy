package project

import "math"

// resolveCaptions checks the `captions` field and fills in its defaults.
func (r *resolver) resolveCaptions(tl *Timeline) {
	c := r.file.Captions
	if c == nil {
		return
	}
	p := fieldPath{}.child("captions")
	out := *c
	if out.Size == 0 {
		out.Size = max(1, tl.Height/18)
	}
	if out.Margin == 0 {
		out.Margin = tl.Height / 18
	}
	switch out.Color {
	case "", "white":
		out.Color = "#ffffff"
	case "black":
		out.Color = "#000000"
	}
	switch {
	case out.File == "":
		r.d.errorf(CodeRequired, p.child("file"), "write the SRT file to burn in; `dalcy captions` makes one")
	case out.Size < 1 || out.Size > 2000:
		r.d.errorf(CodeInvalid, p.child("size"), "size is in pixels, from 1 to 2000")
	case out.Margin < 0 || out.Margin >= tl.Height:
		r.d.errorf(CodeInvalid, p.child("margin"), "margin is in pixels, from 0 to the picture height")
	case !colorRe.MatchString(out.Color):
		r.d.errorf(CodeInvalid, p.child("color"), "invalid color %q; write #RRGGBB, white or black", c.Color)
	default:
		tl.Captions = &out
		// A missing file is only a warning, so that `dalcy captions` can make it from this project.
		if !r.readable(out.File) {
			r.d.warnf(CodeMediaFile, p.child("file"), "caption file %s is not a readable file; run `dalcy captions`", out.File)
		}
	}
}

// ProgramSpan moves a span of a clip's media file, in seconds, to the span of the program that plays it, in seconds. The
// span is cut to what the clip plays and what the ops leave; it reports false when nothing is left. A span that an op
// cut in two keeps the program time from its first surviving part to the end of its last. A span with no length is a
// point, which survives when its frame does. Room is the time up to which the clip keeps playing without a cut after
// the span.
func (tl *Timeline) ProgramSpan(c *PlacedClip, from, to float64) (start, end, room float64, ok bool) {
	fps := float64(tl.FPS)
	// where is the program frame, as a fraction, that plays a time of the media file.
	where := func(file float64) float64 { return (file-c.SoundOffset)*fps - float64(c.In) }
	if rt := c.Retime; rt != nil {
		where = func(file float64) float64 { return rt.Pos((file-c.SoundOffset)*fps - float64(c.In)) }
	}
	base := func(file float64) float64 { return float64(c.Start) + where(file) }
	// The clip's last frame may last past the source's out point, which a retimed clip rounds up to; nothing after it plays.
	played := float64(c.End())
	if rt := c.Retime; rt != nil {
		played = math.Min(played, float64(c.Start)+rt.Pos(float64(c.Out-c.In)))
	}
	lo, hi := math.Max(base(from), float64(c.Start)), math.Min(base(to), played)
	// Spans with a length meet the kept parts in half-open intervals, so one that only touches a part's end is out.
	point := to <= from
	if hi < lo || lo >= played || (!point && hi == lo) {
		return 0, 0, 0, false
	}
	start, end = math.Inf(1), math.Inf(-1)
	for _, s := range tl.Segments() {
		a, b := math.Max(lo, float64(s.From)), math.Min(hi, float64(s.To))
		if b < a || (a == b && (!point || a < float64(s.From) || a >= float64(s.To))) {
			continue
		}
		at := float64(s.At) - float64(s.From)
		start, end, ok = math.Min(start, at+a), math.Max(end, at+b), true
		room = at + math.Min(float64(s.To), float64(c.End()))
	}
	return start / fps, end / fps, room / fps, ok
}
