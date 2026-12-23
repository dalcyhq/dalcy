package inspect

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// checkMattes warns when the matte of a clip's mask is black in every frame of the clip that the program shows: a
// shape_mask then clears the whole picture, and a grade's mask changes none of it. The matte is read at its file's own size
// through the graph the render builds it with, cut to the shown frames and inverted as the mask says, so a matte that is
// black here is black in the render, and a scaled one stays black. A matte with any light in any shown frame passes.
func (r *Report) checkMattes(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	measured, empty := 0, []string{}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			masks := []*project.Mask{c.ShapeMask}
			for _, gr := range c.Grades {
				masks = append(masks, gr.Mask)
			}
			for _, mk := range masks {
				if mk == nil || mk.Matte == nil {
					continue
				}
				parts := shownParts(tl, c)
				if len(parts) == 0 {
					continue
				}
				measured++
				lit := false
				for _, p := range parts {
					got, err := matteLit(ctx, tools, tl, mk, p)
					if err != nil {
						return err
					}
					lit = lit || got
				}
				if !lit {
					empty = append(empty, fmt.Sprintf("clip %s: the matte %s is black in every shown frame, so the mask %s", c.Name(), mk.Matte.File, maskEffect(c, mk)))
				}
			}
		}
	}
	switch {
	case measured == 0:
	case len(empty) > 0:
		r.add(CheckMatte, StatusWarn, "%s", strings.Join(empty, "; "))
	default:
		r.add(CheckMatte, StatusPass, "Every matte has light in at least one shown frame, measured at the file's own size.")
	}
	return nil
}

func maskEffect(c *project.PlacedClip, mk *project.Mask) string {
	if c.ShapeMask == mk {
		return "clears the whole picture"
	}
	return "changes none of it"
}

// matteLit reports whether the matte of mk has a pixel above black in any frame of the part.
func matteLit(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, mk *project.Mask, p shownPart) (bool, error) {
	args := append([]string{"-hide_banner", "-v", "error", "-nostdin"}, compile.MatteInput(mk)...)
	args = append(args, "-filter_complex", compile.MatteLevels(tl, mk, p.from, p.n), "-map", "[out]", "-f", "null", "-")
	cmd := exec.CommandContext(ctx, tools.FFmpeg, args...)
	cmd.Dir = tl.Dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := ffmpeg.Output(cmd)
	if err != nil {
		return false, fmt.Errorf("failed to read the matte %s: %w: %s", mk.Matte.File, err, strings.TrimSpace(stderr.String()))
	}
	frames := 0
	for _, line := range strings.Split(string(out), "\n") {
		v, ok := strings.CutPrefix(line, "lavfi.signalstats.YMAX=")
		if !ok {
			continue
		}
		frames++
		if strings.TrimSpace(v) != "0" {
			return true, nil
		}
	}
	if frames != p.n {
		return false, fmt.Errorf("failed to read the matte %s: measured %d frames, not the %d the clip shows", mk.Matte.File, frames, p.n)
	}
	return false, nil
}
