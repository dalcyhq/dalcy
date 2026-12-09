package project

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
)

// Limits of a `smooth` clip, which plays a retimed clip with motion-interpolated frames in between.
const (
	// MinSmoothSpeed is the slowest speed that `smooth` takes: 4 times slower than the source.
	MinSmoothSpeed = 0.25
	// MaxSmoothFrames is the most output frames a smooth clip may last. Interpolation costs time for every output
	// frame, so the bound is checked before any render starts.
	MaxSmoothFrames = 1800
	// MinSmoothSide is the least width and height, in pixels, that the interpolator takes. It is the size of the
	// picture after it is fitted to the output size, which can be smaller than the output.
	MinSmoothSide = 32
	// smoothUnit is the finest step of a smooth clip's speed, which keeps the numerator of its fraction (and so the
	// source frames a render that starts inside the clip decodes first) at 99 or less.
	smoothUnit = 100
)

// SmoothFormats are the pixel formats the interpolator takes: the 8-bit planar ones.
var SmoothFormats = []string{"yuv420p", "yuv422p", "yuv444p", "yuvj420p", "yuvj422p", "yuvj444p", "gbrp", "gray"}

// SmoothRule is one precondition of the smooth filter. Refuse returns why a clip does not meet it, in words that
// follow "smooth", or "" when it does. Limit says the rule in words for the guide.
type SmoothRule struct {
	Name   string
	Limit  string
	Refuse func(pc *PlacedClip) string
}

// SmoothRules is every precondition of the smooth filter, in the order they are tried. SmoothRefusal runs it for the
// check and for the render, and the guide lists it, so no rule is stated in two places.
var SmoothRules = []SmoothRule{
	{"video", "a clip of a video file on a video track", func(pc *PlacedClip) string {
		if pc.Info == nil || pc.Info.Video == nil {
			return "needs a clip of a video file on a video track"
		}
		return ""
	}},
	{"opaque", "a picture without an alpha channel", func(pc *PlacedClip) string {
		if v := pc.Info.Video; v.HasAlpha() {
			return fmt.Sprintf("works on opaque video only, and %s plays %s", pc.Name(), v.PixFmt)
		}
		return ""
	}},
	{"pixel format", "an 8-bit planar pixel format: " + joinNames(SmoothFormats), func(pc *PlacedClip) string {
		if v := pc.Info.Video; !slices.Contains(SmoothFormats, v.PixFmt) {
			return fmt.Sprintf("works on 8-bit planar video only, and %s plays %s", pc.Name(), v.PixFmt)
		}
		return ""
	}},
	{"speed below 1", "a `speed` below 1", func(pc *PlacedClip) string {
		rt := pc.Retime
		switch {
		case rt == nil, rt.P > 0 && rt.P >= rt.Q:
			return "needs a `speed` below 1, such as 0.25 or 0.5; this clip plays at the source speed or faster"
		}
		return ""
	}},
	{"constant speed", "one constant `speed`, not keys", func(pc *PlacedClip) string {
		if pc.Retime.P == 0 {
			return "needs one constant `speed`; a keyed speed is not interpolated"
		}
		return ""
	}},
	{"slowest speed", fmt.Sprintf("a `speed` of at least %g", MinSmoothSpeed), func(pc *PlacedClip) string {
		if rt := pc.Retime; float64(rt.P)/float64(rt.Q) < MinSmoothSpeed {
			return fmt.Sprintf("needs a `speed` of at least %g, a slowdown of %g times at most", MinSmoothSpeed, 1/MinSmoothSpeed)
		}
		return ""
	}},
	{"speed step", "a `speed` with at most 2 decimal places", func(pc *PlacedClip) string {
		if smoothUnit%pc.Retime.Q != 0 {
			return "needs a `speed` with at most 2 decimal places, such as 0.25 or 0.4"
		}
		return ""
	}},
	{"seek", "no `seek`", func(pc *PlacedClip) string {
		if pc.Seek {
			return "does not work with `seek`"
		}
		return ""
	}},
	{"length", fmt.Sprintf("a clip of at most %d output frames", MaxSmoothFrames), func(pc *PlacedClip) string {
		if pc.Retime.Frames > MaxSmoothFrames {
			return fmt.Sprintf("takes a clip that lasts at most %d output frames; %s lasts %d", MaxSmoothFrames, pc.Name(), pc.Retime.Frames)
		}
		return ""
	}},
	{"fitted size", fmt.Sprintf("at least %d pixels on each side after the picture is fitted to the output size", MinSmoothSide),
		func(pc *PlacedClip) string {
			// A zero size is not measured: a prober that cannot decode a frame leaves it so.
			if pc.FitW == 0 || pc.FitW >= MinSmoothSide && pc.FitH >= MinSmoothSide {
				return ""
			}
			return fmt.Sprintf("needs a picture of at least %d pixels on each side after it is fitted to the output size; %s fits to %dx%d",
				MinSmoothSide, pc.Name(), pc.FitW, pc.FitH)
		}},
}

func joinNames(names []string) string {
	var s string
	for i, n := range names {
		if i > 0 {
			s += ", "
		}
		s += n
	}
	return s
}

// SmoothRefusal is why the filter cannot make clip pc smooth, or "" when every rule of SmoothRules holds. It reads
// facts the loader sets on the clip (its speed, its probe, the size it fits to), so the check and the render, which
// calls it before it builds the graph, always agree.
func SmoothRefusal(pc *PlacedClip) string {
	for _, rule := range SmoothRules {
		if why := rule.Refuse(pc); why != "" {
			return why
		}
	}
	return ""
}

// Fitter is a Prober that also gives the size a file's picture has after the render's fit. *ffmpeg.Prober implements it.
type Fitter interface {
	Fitted(ctx context.Context, path string, w, h int) (int, int, error)
}

// smooth checks a media clip's `smooth: true`, once its range and speed are read: SmoothRules, with the fitted size
// measured by the render's own scale filter.
func (r *resolver) smooth(tl *Timeline, p fieldPath, kind string, pc *PlacedClip) bool {
	pc.Smooth = true
	why := ""
	switch {
	case kind != KindVideo:
		why = "needs a clip of a video file on a video track"
	default:
		why = SmoothRefusal(pc)
	}
	if why == "" {
		if f, ok := r.prober.(Fitter); ok {
			file := pc.File
			if !filepath.IsAbs(file) {
				file = filepath.Join(r.dir, file)
			}
			w, h, err := f.Fitted(r.ctx, file, tl.Width, tl.Height)
			if err != nil {
				r.d.errorf(CodeMediaFile, p, "cannot measure the picture of %s for smooth: %s", pc.Name(), err)
				return false
			}
			pc.FitW, pc.FitH = w, h
			why = SmoothRefusal(pc)
		}
	}
	if why != "" {
		pc.Smooth = false
		r.d.errorf(CodeEffect, p, "smooth %s", why)
		return false
	}
	return true
}
