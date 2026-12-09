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

// minChange is how far the sharpness of an unmasked blur or sharpen must move from the source's, as a fraction. A
// masked one may cover a small part of the picture, so only the direction of its change counts.
const minChange = 0.02

// flatDetail is the mean difference between neighbouring pixels, on a scale of 0 to 255, below which a frame has no
// detail to blur or sharpen.
const flatDetail = 0.5

// checkSharpness warns when a blur does not soften a clip's picture or a sharpen does not sharpen it. Each effect is
// measured on the clip's source frame where it is strongest, fitted to the output size, against the same frame
// without it. It measures the effect alone, not the render, so what is laid over or under the clip, and the other
// effects, do not count. Only clips of a video file are measured.
func (r *Report) checkSharpness(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	var notes, odd []string
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if c.Kind != project.ClipMedia {
				continue
			}
			for _, gr := range c.Grades {
				if gr.Blur == nil && gr.Sharpen == nil {
					continue
				}
				j, ok := strongest(tl, c, gr)
				if !ok {
					continue // the program cuts the whole clip
				}
				name, ratio, flat, err := measureFocus(ctx, tools, tl, c, gr, j)
				if err != nil {
					return err
				}
				notes = append(notes, fmt.Sprintf("clip %s %s: %.0f%% of the source's sharpness", c.Name(), name, ratio*100))
				blur := gr.Blur != nil
				wrong := blur && ratio >= 1 || !blur && ratio <= 1
				if gr.Mask == nil {
					wrong = blur && ratio > 1-minChange || !blur && ratio < 1+minChange
				}
				switch {
				case flat:
					odd = append(odd, fmt.Sprintf("clip %s has no detail at frame %d for %s to change", c.Name(), j, name))
				case wrong:
					odd = append(odd, fmt.Sprintf("clip %s %s leaves %.0f%% of the source's sharpness", c.Name(), name, ratio*100))
				}
			}
		}
	}
	switch {
	case len(notes) == 0:
	case len(odd) > 0:
		r.add(CheckSharpness, StatusWarn, "%s; a blur should lower the sharpness and a sharpen raise it", strings.Join(odd, "; "))
	default:
		r.add(CheckSharpness, StatusPass, "%s", strings.Join(notes, "; "))
	}
	return nil
}

// strongest returns the clip frame of grade gr, among those the program still shows and the grade's own keys, where
// a blur is widest. A sharpen is constant, so it returns the first shown frame. It reports false when no frame is shown.
func strongest(tl *project.Timeline, c *project.PlacedClip, gr project.Grade) (int, bool) {
	frames := shown(tl, c)
	if len(frames) == 0 {
		return 0, false
	}
	if gr.Blur == nil {
		return frames[0], true
	}
	for _, k := range gr.Blur {
		frames = append(frames, k.Frame)
	}
	best := frames[0]
	for _, f := range frames {
		if gr.Blur.At(float64(f)) > gr.Blur.At(float64(best)) {
			best = f
		}
	}
	return best, true
}

// measureFocus returns the sharpness of clip frame j through grade gr as a fraction of the source frame's, and whether
// the source frame is flat. Both frames are fitted to the output size at their own aspect ratio, without padding.
func measureFocus(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip, gr project.Grade, j int) (string, float64, bool, error) {
	filter := compile.FocusFilter(gr, j)
	name := strings.NewReplacer("=", " ", ":", " ", "sigmaV", "sigma").Replace(filter)
	before, err := decodePicture(ctx, tools, tl, c, j, "")
	if err != nil {
		return "", 0, false, err
	}
	after, err := decodePicture(ctx, tools, tl, c, j, filter+",")
	if err != nil {
		return "", 0, false, err
	}
	b, a := detail(before), detail(after)
	return name, a / math.Max(b, 1e-9), b < flatDetail, nil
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
