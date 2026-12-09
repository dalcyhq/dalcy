package inspect

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

const (
	// minBlendChange is the mean difference, on a scale of 0 to 255 over every colour value, that a blended frame must
	// have from the same frame stacked normally. Below it the mode did nothing a person can see.
	minBlendChange = 1.0
	// minBlendOpacity is the least opacity of a clip at its measured frame. A clip that is nearly clear shows no blend.
	minBlendOpacity = 0.05
	// minBlendSide is the smallest output side that is measured.
	minBlendSide = 16
)

// checkBlend warns when a blended track shows no blend. Each clip is measured at its middle shown frame, in the picture
// the render makes there (compile.Picture, so the blend step is the render's own), against the same frame with the track
// stacked normally. A frame the clip does not show, or shows at under minBlendOpacity, or a picture under
// minBlendSide, is reported as not measured.
func (r *Report) checkBlend(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	var notes, odd, skipped []string
	for i, t := range tl.Tracks {
		if t.Blend == "" {
			continue
		}
		for _, c := range t.Clips {
			frames := shown(tl, c)
			if len(frames) == 0 {
				skipped = append(skipped, fmt.Sprintf("track %s clip %s: no frame is shown", t.Name, c.Name()))
				continue
			}
			j := frames[1]
			where := fmt.Sprintf("track %s %s clip %s at frame %d", t.Name, t.Blend, c.Name(), c.Start+j)
			switch {
			case compile.OpacityAt(c, j) < minBlendOpacity:
				skipped = append(skipped, fmt.Sprintf("%s: the clip is under %g%% opaque there", where, minBlendOpacity*100))
				continue
			case min(tl.Width, tl.Height) < minBlendSide:
				skipped = append(skipped, fmt.Sprintf("%s: picture %dx%d is under %dx%d", where, tl.Width, tl.Height, minBlendSide, minBlendSide))
				continue
			}
			d, err := blendChange(ctx, tools, tl, i, c.Start+j)
			if err != nil {
				return err
			}
			text := fmt.Sprintf("%s: differs from normal stacking by %.1f of 255", where, d)
			notes = append(notes, text)
			if d < minBlendChange {
				odd = append(odd, text)
			}
		}
	}
	switch {
	case len(notes)+len(skipped) == 0:
	case len(odd) > 0:
		r.add(CheckBlend, StatusWarn, "a blend shows as normal stacking: %s", strings.Join(odd, "; "))
	case len(notes) > 0:
		r.add(CheckBlend, StatusPass, "%s", strings.Join(notes, "; "))
	}
	if len(skipped) > 0 {
		r.add(CheckBlend, StatusPass, "not measured: %s", strings.Join(skipped, "; "))
	}
	return nil
}

// blendChange returns how far the picture at timeline frame f is from the one with track i stacked normally: the mean
// absolute difference of the colour values, on a scale of 0 to 255.
func blendChange(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, i, f int) (float64, error) {
	plain := *tl
	plain.Tracks = slices.Clone(tl.Tracks)
	track := *tl.Tracks[i]
	track.Blend = ""
	plain.Tracks[i] = &track
	a, err := renderFrame(ctx, tools, tl, f)
	if err != nil {
		return 0, err
	}
	b, err := renderFrame(ctx, tools, &plain, f)
	if err != nil {
		return 0, err
	}
	if len(a) != len(b) || len(a) == 0 {
		return 0, fmt.Errorf("failed to measure a blend at frame %d: ffmpeg wrote %d and %d bytes", f, len(a), len(b))
	}
	sum := 0.0
	for k := range a {
		sum += math.Abs(float64(a[k]) - float64(b[k]))
	}
	return sum / float64(len(a)), nil
}

// renderFrame returns the raw rgb24 bytes of timeline frame f, made by the graph the render uses.
func renderFrame(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, f int) ([]byte, error) {
	args, graph, err := compile.Picture(tl, compile.Window{From: f, To: f + 1}, "outv")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "dalcy-blend-")
	if err != nil {
		return nil, fmt.Errorf("failed to measure a blend: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "graph.txt")
	if err := os.WriteFile(file, []byte(graph), 0o600); err != nil {
		return nil, fmt.Errorf("failed to measure a blend: %w", err)
	}
	args = append(args, "-v", "error", "-/filter_complex", file, "-map", "[outv]", "-frames:v", "1", "-pix_fmt", "rgb24", "-f", "rawvideo", "-")
	cmd := exec.CommandContext(ctx, tools.FFmpeg, args...)
	cmd.Dir = tl.Dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to measure a blend at frame %d: %w", f, err)
	}
	return out, nil
}
