package inspect

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// edgeTolerance is how far, in pixels, an edge of the measured matte may be from the edge the keys give. A hard edge is
// cut on pixel centres, so it is off by up to half a pixel; a feathered one is measured where the matte is half, which
// is half the feather inside the edge, so that is added.
const edgeTolerance = 1.0

// MinMeasuredSize is the smallest extent, in pixels, on both axes of a keyed window for its size to be measured. Below it
// the matte is a few rows or columns of pixel centres, and which of them it holds, and so how wide a row of an ellipse is,
// depends on where the edge falls between pixels, not on the size the keys give. Position is still checked.
const MinMeasuredSize = 8.0

// checkWindows warns when the matte of a keyed window, drawn by the expression the render uses, is not where, or the size,
// the keys give at the clip's first, middle or last frame, or when the keys leave the window as it is. It measures the
// compiled matte, not the footage, so a grade too small to see is still checked.
func (r *Report) checkWindows(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	keyed, odd, notes := 0, []string{}, []string{}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			masks := []*project.Mask{c.ShapeMask}
			for _, gr := range c.Grades {
				masks = append(masks, gr.Mask)
			}
			for _, mk := range masks {
				if mk == nil || mk.Window == nil || !mk.Window.Keyed() {
					continue
				}
				frames := shown(tl, c)
				if len(frames) == 0 {
					continue
				}
				keyed++
				w := mk.Window
				if !w.Moves() {
					odd = append(odd, fmt.Sprintf("clip %s: the keys of its window all have the same value, so the window does not change", c.Name()))
				}
				for _, j := range frames {
					got, err := matteBox(ctx, tools, tl, w, j)
					if err != nil {
						return err
					}
					p, n := JudgeWindow(w, j, got)
					for _, m := range p {
						odd = append(odd, "clip "+c.Name()+": "+m)
					}
					for _, m := range n {
						notes = append(notes, "clip "+c.Name()+": "+m)
					}
				}
			}
		}
	}
	switch {
	case keyed == 0:
	case len(odd) > 0:
		r.add(CheckWindowMotion, StatusWarn, "%s", strings.Join(odd, "; "))
	default:
		msg := "every keyed window's matte has the position its keys give, and the size where a size was measured"
		if len(notes) > 0 {
			msg += "; " + strings.Join(notes, "; ")
		}
		r.add(CheckWindowMotion, StatusPass, "%s", msg)
	}
	return nil
}

// JudgeWindow compares the box a matte fills (left, top, right, bottom, as matteBox gives it) at a frame of the clip with
// the window the keys give there, and returns the problems and the notes about what it could not measure. The expected
// window comes from the keys' own interpolation, project.Window.Box. Position and size are judged apart, so a window that
// grows about a fixed centre is judged by its size alone.
func JudgeWindow(w *project.Window, frame int, got [4]float64) (problems, notes []string) {
	x, y, bw, bh := w.Box(frame)
	tol := edgeTolerance + w.Feather/2
	if got[0] < -1e5 && min(bw, bh) < MinMeasuredSize {
		return nil, []string{fmt.Sprintf("nothing measured at frame %d: window too thin", frame)}
	}
	cx, cy, gw, gh := (got[0]+got[2])/2, (got[1]+got[3])/2, got[2]-got[0], got[3]-got[1]
	if math.Abs(cx-(x+bw/2)) > tol || math.Abs(cy-(y+bh/2)) > tol {
		problems = append(problems, fmt.Sprintf("at frame %d the matte is centred at %.1f,%.1f; the keys say %.1f,%.1f",
			frame, cx, cy, x+bw/2, y+bh/2))
	}
	if min(bw, bh) < MinMeasuredSize {
		return problems, append(notes, fmt.Sprintf("size not measured at frame %d: window too thin", frame))
	}
	// A feathered ellipse is half covered at a depth that is not the same distance from its edge all round, so the size of
	// the half-covered part is not the size the keys give; only a hard ellipse and a rectangle have a size to compare.
	if w.Ellipse && w.Feather > 0 {
		return problems, append(notes, fmt.Sprintf("size not measured at frame %d: feathered ellipse", frame))
	}
	// The tolerance is the raster step: an edge is found to within a pixel on each side, and the row or column of pixel
	// centres nearest the middle of an ellipse can lie half a pixel off it, which shortens its chord.
	wTol, hTol := 2*tol, 2*tol
	if w.Ellipse {
		wTol += bw / (2 * bh * bh)
		hTol += bh / (2 * bw * bw)
	}
	if math.Abs(gw-bw) > wTol || math.Abs(gh-bh) > hTol {
		problems = append(problems, fmt.Sprintf("at frame %d the matte is %.1f by %.1f; the keys say %.1f by %.1f", frame, gw, gh, bw, bh))
	}
	return problems, notes
}

// matteBox draws the matte of w at a clip frame and returns the box it fills: the left, top, right and bottom edge of
// the pixels where it is at least half, in pixels from the upper left. An empty matte gives a box far outside the picture.
func matteBox(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, w *project.Window, frame int) ([4]float64, error) {
	out, err := exec.CommandContext(ctx, tools.FFmpeg, "-hide_banner", "-v", "error", "-nostdin", "-filter_complex",
		compile.WindowMatte(tl, w, frame)+"[m]", "-map", "[m]", "-frames:v", "1", "-f", "rawvideo", "-").Output()
	if err != nil {
		return [4]float64{}, fmt.Errorf("failed to draw the matte of a keyed window at clip frame %d: %w", frame, err)
	}
	if len(out) != tl.Width*tl.Height {
		return [4]float64{}, fmt.Errorf("failed to draw the matte of a keyed window at clip frame %d: "+
			"ffmpeg wrote %d bytes, not the %d of a %dx%d gray frame", frame, len(out), tl.Width*tl.Height, tl.Width, tl.Height)
	}
	box := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for i, b := range out {
		if b < 128 {
			continue
		}
		x, y := float64(i%tl.Width), float64(i/tl.Width)
		box = [4]float64{min(box[0], x), min(box[1], y), max(box[2], x+1), max(box[3], y+1)}
	}
	if box[0] > box[2] {
		return [4]float64{-1e6, -1e6, -1e6, -1e6}, nil
	}
	return box, nil
}
