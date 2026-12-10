package inspect

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

const (
	// minChange is how far the sharpness of an unmasked blur or sharpen must move from the source's, as a fraction. A
	// masked one may cover a small part of the picture, so only the direction of its change counts.
	minChange = 0.02
	// flatDetail is the mean difference between neighbouring pixels, on a scale of 0 to 255, below which a frame has
	// no detail to blur or sharpen.
	flatDetail = 0.5
	// minFocusSide is the smallest fitted picture side the check measures. A smaller picture has too few
	// neighbouring pixels for its sharpness to mean anything, and is reported as not measured.
	minFocusSide = 16
)

// checkSharpness warns when a blur does not soften a clip's picture or a sharpen does not sharpen it. Each effect is
// measured on the shown clip frame where it is strongest, fitted to the output size, through the graph the render
// uses for it (compile.GradeFrame, mask included), against the same frame without it. It measures the effect alone,
// not the render, so what is laid over or under the clip, and the other effects, do not count. Only clips of a video
// file are measured.
func (r *Report) checkSharpness(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	var notes, odd, skipped []string
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if c.Kind != project.ClipMedia {
				continue
			}
			for _, gr := range c.Grades {
				if gr.Blur == nil && gr.Sharpen == nil {
					continue
				}
				what := focusName(gr)
				j, ok := strongest(tl, c, gr)
				if !ok {
					skipped = append(skipped, fmt.Sprintf("clip %s %s: no frame is shown", c.Name(), what))
					continue
				}
				m, err := measureFocus(ctx, tools, tl, c, gr, j)
				if err != nil {
					return err
				}
				where := fmt.Sprintf("clip %s %s at frame %d", c.Name(), what, j)
				if m.w < minFocusSide || m.h < minFocusSide {
					skipped = append(skipped, fmt.Sprintf("%s: picture %dx%d is under %dx%d", where, m.w, m.h, minFocusSide, minFocusSide))
					continue
				}
				text := fmt.Sprintf("%s: %.0f%% of the source's sharpness", where, m.ratio*100)
				notes = append(notes, text)
				blur := gr.Blur != nil
				wrong := blur && m.ratio >= 1 || !blur && m.ratio <= 1
				if gr.Mask == nil {
					wrong = blur && m.ratio > 1-minChange || !blur && m.ratio < 1+minChange
				}
				switch {
				case m.flat:
					odd = append(odd, fmt.Sprintf("%s: the source has no detail to change", where))
				case wrong:
					odd = append(odd, text)
				}
			}
		}
	}
	if len(notes)+len(skipped) == 0 {
		return nil
	}
	parts := notes
	if len(odd) > 0 {
		parts = append(odd, "a blur should lower the sharpness and a sharpen raise it")
	}
	if len(skipped) > 0 {
		parts = append(parts, "not measured: "+strings.Join(skipped, ", "))
	}
	status := StatusPass
	if len(odd)+len(skipped) > 0 {
		status = StatusWarn
	}
	r.add(CheckSharpness, status, "%s", strings.Join(parts, "; "))
	return nil
}

// focusName names a blur or sharpen and says whether it is masked, for the report.
func focusName(gr project.Grade) string {
	name := "sharpen"
	if gr.Blur != nil {
		name = "blur"
	}
	if gr.Mask != nil {
		return "masked " + name
	}
	return name
}

// strongest returns the clip frame, among those the program shows, where grade gr is strongest. A blur's radius
// changes linearly or eased between keys, so its widest shown frame is a key inside a shown run or the first or last
// frame of a run. A sharpen is constant, so it returns the first shown frame. It reports false when no frame is shown.
func strongest(tl *project.Timeline, c *project.PlacedClip, gr project.Grade) (int, bool) {
	parts := shownParts(tl, c)
	if len(parts) == 0 {
		return 0, false
	}
	if gr.Blur == nil {
		return parts[0].from, true
	}
	var frames []int
	for _, p := range parts {
		frames = append(frames, p.from, p.from+p.n-1)
		for _, k := range gr.Blur {
			if k.Frame >= p.from && k.Frame < p.from+p.n {
				frames = append(frames, k.Frame)
			}
		}
	}
	best := frames[0]
	for _, f := range frames {
		if gr.Blur.At(float64(f)) > gr.Blur.At(float64(best)) {
			best = f
		}
	}
	return best, true
}

// focusShot is one measurement of a blur or sharpen: the frame's sharpness through the effect as a fraction of the
// source frame's, whether the source frame is flat, and the fitted picture's size.
type focusShot struct {
	ratio float64
	flat  bool
	w, h  int
}

// measureFocus measures grade gr at clip frame j. Both frames are fitted to the output size at their own aspect
// ratio, without padding, and the effect goes through compile.GradeFrame, so a mask limits it as in the render.
func measureFocus(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip, gr project.Grade, j int) (focusShot, error) {
	graph, format, inputs := compile.GradeFrame(tl, c, gr, j)
	// The frame without the effect is put in the format the graph leaves the frame in, so that a mask, which merges in
	// 4:2:0, does not count its own color subsampling as a loss of sharpness.
	before, err := decodePicture(ctx, tools, tl, c, j, "format="+format+",")
	if err != nil {
		return focusShot{}, err
	}
	shot := focusShot{w: before.w, h: before.h}
	if before.w < minFocusSide || before.h < minFocusSide {
		return shot, nil
	}
	after, err := decodePicture(ctx, tools, tl, c, j, "null[src];"+graph+";[graded]", inputs...)
	if err != nil {
		return focusShot{}, err
	}
	b, a := detail(before), detail(after)
	shot.ratio, shot.flat = a/math.Max(b, 1e-9), b < flatDetail
	return shot, nil
}

// detail is the mean absolute difference, over the three colors, between each pixel of a picture and the next one to
// its right and the next one below it.
func detail(pic picture) float64 {
	var sum float64
	var n int
	row := 3 * pic.w
	for i, v := range pic.rgb {
		if i%row < row-3 {
			sum += math.Abs(float64(v) - float64(pic.rgb[i+3]))
			n++
		}
		if i+row < len(pic.rgb) {
			sum += math.Abs(float64(v) - float64(pic.rgb[i+row]))
			n++
		}
	}
	return sum / float64(max(n, 1))
}
