package project

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// Matte is a matte file: a video whose luma is the matte of a mask, from the clip's first frame, white where the mask
// shows the picture. It is scaled to the clip's fitted picture.
type Matte struct {
	// File is the matte file, relative to the project's directory unless absolute.
	File string
	// Range is the range the file's luma is coded in, "tv" (16 to 235) or "pc" (0 to 255), which the render expands.
	Range string
}

// matte reads `matte: {file}` of a mask on clip pc: the file is checked against the limits above, its size and length
// against the clip's, and named in the timeline's MatteFiles. Every refusal names the file and the field. A mask that is
// not on a clip (a layer effect's) takes no matte.
func (r *resolver) matte(tl *Timeline, p fieldPath, raw any, pc *PlacedClip) (*Matte, bool) {
	fields, _ := raw.(map[string]any)
	if !r.onlyFields(p, fields, fieldSets["matte"]...) {
		return nil, false
	}
	file, _ := fields["file"].(string)
	switch {
	case pc == nil:
		r.d.errorf(CodeEffect, p, "only a clip's mask takes a matte; a layer effect has no clip to follow it")
		return nil, false
	case file == "":
		r.d.errorf(CodeRequired, p.child("file"), "matte takes a `file`, a video of the matte")
		return nil, false
	case pc.Length() > MaxMatteFrames:
		r.d.errorf(CodeRange, p, "a clip of %d frames is too long for the matte %s; the most is %d frames", pc.Length(), file, MaxMatteFrames)
		return nil, false
	}
	path := r.abs(file)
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
	if pc.Info != nil && pc.Info.Video != nil {
		cw, ch = pc.Info.Video.Width, pc.Info.Video.Height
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
	if have := v.FramesAt(tl.FPS); have < pc.Length() {
		r.d.errorf(CodeRange, p.child("file"), "matte file %s has %d frames at %d fps; the clip needs %d, counted from the clip's first frame",
			file, have, tl.FPS, pc.Length())
		return nil, false
	}
	rng := "tv"
	if v.ColorRange == "pc" || strings.HasPrefix(v.PixFmt, "yuvj") || strings.HasPrefix(v.PixFmt, "gray") {
		rng = "pc"
	}
	if !slices.Contains(tl.MatteFiles, filepath.Clean(file)) {
		tl.MatteFiles = append(tl.MatteFiles, filepath.Clean(file))
	}
	return &Matte{File: filepath.Clean(file), Range: rng}, true
}
