package inspect

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"math"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// A vignette must lower the corners' share of the centre's brightness by at least minVignetteDrop, and a balance must
// move the mean of a color by at least minBalanceShift levels of 255.
const (
	minVignetteDrop = 0.02
	minBalanceShift = 0.5
)

// checkGradeEffects warns about a `balance` or `vignette` that did not move the picture the way it says. It decodes the
// middle shown frame of the clip with and without the effect and compares them, so the result is in the pixels and not
// in the filter text. A masked effect is not measured, because the frame is decoded without the mask: the report says
// which were left unverified.
func (r *Report) checkGradeEffects(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	checked, odd, skipped := 0, []string{}, []string{}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			frames := shown(tl, c)
			if c.Kind != project.ClipMedia || len(frames) == 0 { // a color clip has no file to decode
				continue
			}
			decode := func(then string) (picture, error) { return decodePicture(ctx, tools, tl, c, frames[1], then) }
			for _, gr := range c.Grades {
				switch {
				case compile.GradeFilters(gr) == "":
					continue
				case gr.Mask != nil:
					skipped = append(skipped, c.Name())
					continue
				}
				problem, err := gradeProblem(gr, decode)
				if err != nil {
					return err
				}
				checked++
				if problem != "" {
					odd = append(odd, fmt.Sprintf("clip %s: %s", c.Name(), problem))
				}
			}
		}
	}
	note := ""
	if len(skipped) > 0 {
		note = fmt.Sprintf("; the masked effects of clip %s were not measured", strings.Join(skipped, ", "))
	}
	switch {
	case checked+len(skipped) == 0:
	case checked == 0:
		r.add(CheckGradeEffect, StatusPass, "no unmasked balance or vignette to measure%s", note)
	case len(odd) > 0:
		r.add(CheckGradeEffect, StatusWarn, "%s%s", strings.Join(odd, "; "), note)
	default:
		r.add(CheckGradeEffect, StatusPass, "every unmasked balance and vignette moved its clip's middle frame as asked%s", note)
	}
	return nil
}

// gradeProblem says how the frame with a balance or vignette differs from the frame without it, or "" when it is as
// asked. decode returns the clip's frame after the filter text it is given. Each zone of a balance is measured alone,
// so opposite offsets in two zones cannot cancel.
func gradeProblem(gr project.Grade, decode func(string) (picture, error)) (string, error) {
	before, err := decode("")
	if err != nil {
		return "", err
	}
	if gr.Vignette != 0 {
		after, err := decode(compile.GradeFilters(gr) + ",")
		if err != nil {
			return "", err
		}
		b, a := cornerRatio(before), cornerRatio(after)
		if a < b*(1-minVignetteDrop) {
			return "", nil
		}
		return fmt.Sprintf("the vignette leaves the corners at %.0f%% of the centre, was %.0f%%", a*100, b*100), nil
	}
	var bad []string
	for i, zone := range project.BalanceZones {
		alone := project.Balance{KeepLightness: gr.Balance.KeepLightness}
		alone.Offsets[i] = gr.Balance.Offsets[i]
		if alone.Offsets[i] == [3]float64{} {
			continue
		}
		after, err := decode(compile.GradeFilters(project.Grade{Balance: &alone}) + ",")
		if err != nil {
			return "", err
		}

		for j, color := range project.BalanceColors {
			want := alone.Offsets[i][j]
			if want == 0 {
				continue
			}
			var shift float64
			for p := j; p < len(before.rgb); p += 3 {
				shift += float64(after.rgb[p]) - float64(before.rgb[p])
			}
			if shift /= float64(len(before.rgb) / 3); shift*want <= 0 || math.Abs(shift) < minBalanceShift {
				bad = append(bad, fmt.Sprintf("%s %s %+g moved the mean by %+.1f of 255", zone, color, want, shift))
			}
		}
	}
	return strings.Join(bad, ", "), nil
}

// cornerRatio is the mean brightness of the four corner eighths of a picture over that of its middle quarter.
func cornerRatio(pic picture) float64 {
	w, h, rgb := pic.w, pic.h, pic.rgb
	mean := func(x0, y0, x1, y1 int) (sum, n float64) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				i := 3 * (y*w + x)
				sum += float64(rgb[i]) + float64(rgb[i+1]) + float64(rgb[i+2])
				n += 3
			}
		}
		return sum, n
	}
	var cs, cn float64
	for _, o := range [][2]int{{0, 0}, {w - w/8, 0}, {0, h - h/8}, {w - w/8, h - h/8}} {
		s, n := mean(o[0], o[1], o[0]+w/8, o[1]+h/8)
		cs, cn = cs+s, cn+n
	}
	ms, mn := mean(3*w/8, 3*h/8, 5*w/8, 5*h/8)
	if ms == 0 {
		return 1
	}
	return (cs / cn) / (ms / mn)
}

// picture is a decoded frame with the size the decoder gave it.
type picture struct {
	w, h int
	rgb  []byte
}

// decodePicture decodes frame j of clip c through the filter text `then` (empty for none) as a PNG, so the picture
// carries its own size: a source of another aspect ratio than the output is fitted, and its size is read, not guessed.
// inputs opens the other files `then` reads, as sourceOutput says.
func decodePicture(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip, j int, then string, inputs ...string) (picture, error) {
	out, err := sourceOutput(ctx, tools, tl, c, j, then+"format=rgb24", inputs, "-f", "image2pipe", "-c:v", "png")
	if err != nil {
		return picture{}, err
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		return picture{}, fmt.Errorf("failed to read the frame of clip %s: %w", c.Name(), err)
	}
	b := img.Bounds()
	pic := picture{w: b.Dx(), h: b.Dy(), rgb: make([]byte, 0, 3*b.Dx()*b.Dy())}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			pic.rgb = append(pic.rgb, byte(r>>8), byte(g>>8), byte(bl>>8))
		}
	}
	return pic, nil
}
