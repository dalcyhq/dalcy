package project

import (
	"fmt"
	"slices"
)

// Limits of a `smooth` clip, which plays a retimed clip with motion-interpolated frames in between.
const (
	// MinSmoothSpeed is the slowest speed that `smooth` takes: 4 times slower than the source.
	MinSmoothSpeed = 0.25
	// MaxSmoothFrames is the most output frames a smooth clip may last. Interpolation costs time for every output
	// frame, so the bound is checked before any render starts.
	MaxSmoothFrames = 1800
	// smoothUnit is the finest step of a smooth clip's speed, which keeps the numerator of its fraction (and so the
	// source frames a render that starts inside the clip decodes first) at 99 or less.
	smoothUnit = 100
)

// SmoothFormats are the pixel formats the interpolator takes: the 8-bit planar ones.
var SmoothFormats = []string{"yuv420p", "yuv422p", "yuv444p", "yuvj420p", "yuvj422p", "yuvj444p", "gbrp", "gray"}

// smooth checks a media clip's `smooth: true`, once its range and speed are read. Only a clip of a video file that
// plays at a constant speed from MinSmoothSpeed up to, not including, 1 can show interpolated frames.
func (r *resolver) smooth(p fieldPath, kind string, c Clip, pc *PlacedClip) bool {
	rt := pc.Retime
	var why string
	switch {
	case kind != KindVideo || pc.Info == nil || pc.Info.Video == nil:
		why = "needs a clip of a video file on a video track"
	case pc.Info.Video.HasAlpha():
		why = fmt.Sprintf("works on opaque video only, and %s plays %s", pc.Name(), pc.Info.Video.PixFmt)
	case !slices.Contains(SmoothFormats, pc.Info.Video.PixFmt):
		why = fmt.Sprintf("works on 8-bit planar video only, and %s plays %s", pc.Name(), pc.Info.Video.PixFmt)
	case c.Speed == nil:
		why = "needs a `speed` below 1, such as 0.25 or 0.5"
	case rt == nil || (rt.P > 0 && rt.P >= rt.Q):
		why = "needs a `speed` below 1, such as 0.25 or 0.5; this clip plays at the source speed or faster"
	case rt.P == 0:
		why = "needs one constant `speed`; a keyed speed is not interpolated"
	case float64(rt.P)/float64(rt.Q) < MinSmoothSpeed:
		why = fmt.Sprintf("needs a `speed` of at least %g, a slowdown of %g times at most", MinSmoothSpeed, 1/MinSmoothSpeed)
	case smoothUnit%rt.Q != 0:
		why = "needs a `speed` with at most 2 decimal places, such as 0.25 or 0.4"
	case c.Seek:
		why = "does not work with `seek`"
	case rt.Frames > MaxSmoothFrames:
		why = fmt.Sprintf("takes a clip that lasts at most %d output frames; %s lasts %d", MaxSmoothFrames, pc.Name(), rt.Frames)
	default:
		pc.Smooth = true
		return true
	}
	r.d.errorf(CodeEffect, p, "smooth %s", why)
	return false
}
