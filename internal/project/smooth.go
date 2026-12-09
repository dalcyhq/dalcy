package project

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

// Limits of a `smooth` clip, which plays a retimed clip with motion-interpolated frames in between.
const (
	// MinSmoothSpeed is the slowest speed that `smooth` takes: 4 times slower than the source.
	MinSmoothSpeed = 0.25
	// MaxSmoothFrames is the most output frames a smooth clip may last. Interpolation costs time for every output
	// frame, so the bound is checked before any render starts.
	MaxSmoothFrames = 1800
	// MaxSmoothScan is the most frames a smooth clip's video file may have. The check decodes every frame of the file
	// to see whether its picture changes size, so the scan is bounded here, before it starts.
	MaxSmoothScan = 3600
	// SmoothChangeMargin is how many frames past a clip's last frame a change of the picture must come to leave the clip
	// alone: FFmpeg's fps and trim need to see the frames after the last one to give it.
	SmoothChangeMargin = 2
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
	{"scan length", fmt.Sprintf("a video file of at most %d frames", MaxSmoothScan), func(pc *PlacedClip) string {
		if n := smoothFileFrames(pc.Info.Video); n > MaxSmoothScan {
			return fmt.Sprintf("needs a video file of at most %d frames, to scan its picture for a change of size; %s has about %d; cut the file shorter first",
				MaxSmoothScan, pc.Media, n)
		}
		return ""
	}},
	{"constant picture", fmt.Sprintf("the same %s in every frame, from the start of the file to %d frames after the clip's end", pictureMemberNames(), SmoothChangeMargin),
		func(pc *PlacedClip) string {
			if pc.PictureChange != "" {
				return fmt.Sprintf("needs the same picture in every frame from the start of its file to %d frames after the clip's end, because a change of size, pixel format, color matrix, color range or chroma location makes FFmpeg rebuild its filters and count frames again, and the other members are refused as a precaution, not measured; %s: %s", SmoothChangeMargin, pc.Name(), pc.PictureChange)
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

// pictureMemberNames lists the members of the tuple the scan compares, for the rule's limit.
func pictureMemberNames() string {
	var names []string
	for _, m := range ffmpeg.PictureMembers {
		names = append(names, m.Name)
	}
	return strings.Join(names, ", ")
}

// smoothFileFrames is the number of frames the file's video stream holds, as the container counts them, or as its
// length and rate give them.
func smoothFileFrames(v *ffmpeg.VideoStream) int {
	if v.Frames > 0 {
		return v.Frames
	}
	if v.RateDen <= 0 {
		return 0
	}
	return int(math.Ceil(v.Duration * float64(v.RateNum) / float64(v.RateDen)))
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

// Fitter is a Prober that also measures a file's picture: its size after the render's fit, and whether its geometry
// changes anywhere in the file. *ffmpeg.Prober implements it.
type Fitter interface {
	Fitted(ctx context.Context, path string, w, h int) (int, int, error)
	PictureChange(ctx context.Context, path string) (string, float64, error)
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
			change, at, err := f.PictureChange(r.ctx, file)
			if err != nil {
				r.d.errorf(CodeMediaFile, p, "cannot scan the picture of %s for smooth: %s", pc.Name(), err)
				return false
			}
			// FFmpeg's trim has seen its last frame before a later change arrives, and stops the clip's chain, when the change is
			// a margin of frames past the clip's last frame.
			if change != "" && at < pc.Info.Video.StartTime+float64(pc.Out+SmoothChangeMargin)/float64(tl.FPS) {
				pc.PictureChange = change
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
