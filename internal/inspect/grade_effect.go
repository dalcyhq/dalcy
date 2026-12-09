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

// A vignette must lower the corners' share of the centre's brightness by at least minVignetteDrop, and a balance must
// move the mean of a color by at least minBalanceShift levels of 255.
const (
	minVignetteDrop = 0.02
	minBalanceShift = 0.5
)

// checkGradeEffects warns about a `balance` or `vignette` that did not move the picture the way it says. It decodes the
// middle shown frame of the clip with and without the effect and compares them, so the result is in the pixels and not
// in the filter text. A masked effect is judged by direction only, because its mask may cover a small part.
func (r *Report) checkGradeEffects(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	checked, odd := 0, []string{}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			frames := shown(tl, c)
			if c.Kind != project.ClipMedia || len(frames) == 0 { // a color clip has no file to decode
				continue
			}
			for _, gr := range c.Grades {
				text := compile.GradeFilters(gr)
				if text == "" {
					continue
				}
				before, err := sourceFrame(ctx, tools, tl, c, frames[1], "format=rgb24")
				if err != nil {
					return err
				}
				after, err := sourceFrame(ctx, tools, tl, c, frames[1], text+",format=rgb24")
				if err != nil {
					return err
				}
				checked++
				if problem := gradeProblem(tl, gr, before, after); problem != "" {
					odd = append(odd, fmt.Sprintf("clip %s: %s", c.Name(), problem))
				}
			}
		}
	}
	switch {
	case checked == 0:
	case len(odd) > 0:
		r.add(CheckGradeEffect, StatusWarn, "%s", strings.Join(odd, "; "))
	default:
		r.add(CheckGradeEffect, StatusPass, "every balance and vignette moved its clip's middle frame as asked")
	}
	return nil
}

// gradeProblem says how the frame after a balance or vignette differs from what it should be, or "" when it is right.
func gradeProblem(tl *project.Timeline, gr project.Grade, before, after []byte) string {
	need := 1.0 // how much of the full change a masked effect has to show: only its direction
	if gr.Mask != nil {
		need = 0
	}
	if gr.Vignette != 0 {
		b, a := cornerRatio(tl.Width, tl.Height, before), cornerRatio(tl.Width, tl.Height, after)
		if a < b*(1-minVignetteDrop*need) && a < b {
			return ""
		}
		return fmt.Sprintf("the vignette leaves the corners at %.0f%% of the centre, was %.0f%%", a*100, b*100)
	}
	var bad []string
	for j, color := range project.BalanceColors {
		var want, shift float64
		for i := range project.BalanceZones {
			want += gr.Balance.Offsets[i][j]
		}
		if want == 0 {
			continue
		}
		for p := j; p < len(before); p += 3 {
			shift += float64(after[p]) - float64(before[p])
		}
		shift /= float64(len(before) / 3)
		if shift*want <= 0 || math.Abs(shift) < minBalanceShift*need {
			bad = append(bad, fmt.Sprintf("%s offsets %+g moved the mean by %+.1f of 255", color, want, shift))
		}
	}
	return strings.Join(bad, ", ")
}

// cornerRatio is the mean brightness of the four corner eighths of an rgb24 picture over that of its middle quarter.
func cornerRatio(w, h int, rgb []byte) float64 {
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
