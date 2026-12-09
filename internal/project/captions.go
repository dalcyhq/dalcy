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

// ProgramTime moves a time in a clip's media file, in seconds, to the time in the program, in seconds. It reports
// false when the clip does not play that time, or an op cut it away.
func (tl *Timeline) ProgramTime(c *PlacedClip, file float64) (float64, bool) {
	fps := float64(tl.FPS)
	source := (file - c.SoundOffset) * fps
	if source < float64(c.In) || source >= float64(c.Out) {
		return 0, false
	}
	base := float64(c.Start) + source - float64(c.In)
	for _, s := range tl.Segments() {
		if base >= float64(s.From) && base < float64(s.To) {
			return math.Max(0, float64(s.At)+base-float64(s.From)) / fps, true
		}
	}
	return 0, false
}
