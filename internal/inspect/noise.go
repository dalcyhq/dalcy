package inspect

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// A denoise that leaves more than maxNoise of the grain did not clean the picture, and one that leaves less than
// minEdge of its sharpest edges softened it.
const (
	maxNoise = 0.9
	minEdge  = 0.8
	// A frame whose flat blocks vary less than this, in 8-bit levels, has no grain to measure.
	minGrain = 0.5
	// The measure needs 8x8 blocks of 4x4 means: a fitted picture narrower or lower than this is not measured.
	minNoiseSide = 16
)

// checkNoise warns about a clip with `video_denoise` whose grain does not fall, or whose edges go soft, at its middle
// shown frame. Both are measured on the clip's own frames through the filters the render used, on a centre crop so
// that a slow method stays quick.
func (r *Report) checkNoise(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	n, odd, skipped, kept := 0, []string{}, []string{}, []string{}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			frames := shown(tl, c)
			if c.VideoDenoise == nil || len(frames) == 0 {
				continue
			}
			n++
			before, err := noiseOf(ctx, tools, tl, c, frames[1], false)
			if err != nil {
				return err
			}
			if before.w < minNoiseSide || before.h < minNoiseSide {
				skipped = append(skipped, fmt.Sprintf("clip %s is %dx%d", c.Name(), before.w, before.h))
				continue
			}
			after, err := noiseOf(ctx, tools, tl, c, frames[1], true)
			if err != nil {
				return err
			}
			if before.grain < minGrain {
				odd = append(odd, fmt.Sprintf("clip %s has no grain to remove (%.2f)", c.Name(), before.grain))
				continue
			}
			noise, edge := after.grain/before.grain, after.edge/max(before.edge, 1)
			text := fmt.Sprintf("clip %s: grain %.0f%% of source, edges %.0f%% (steps of %.0f levels)", c.Name(), noise*100, edge*100, before.edge)
			if noise > maxNoise || edge < minEdge {
				odd = append(odd, text)
			}
			kept = append(kept, text)
		}
	}
	if n == 0 {
		return nil
	}
	// One entry holds the counts: n clips have video_denoise, len(skipped) of them were too small to measure.
	counts := fmt.Sprintf("%d of %d denoised clips measured", n-len(skipped), n)
	if len(skipped) > 0 {
		counts += fmt.Sprintf(", %d too small to measure (%s; the check needs at least %dx%d)",
			len(skipped), strings.Join(skipped, ", "), minNoiseSide, minNoiseSide)
	}
	rule := fmt.Sprintf("a denoise should leave less than %.0f%% of the grain and at least %.0f%% of the edges", maxNoise*100, minEdge*100)
	switch {
	case len(odd) > 0:
		r.add(CheckNoise, StatusWarn, "%s; %s; %s", counts, strings.Join(odd, "; "), rule)
	case len(skipped) > 0:
		r.add(CheckNoise, StatusWarn, "%s; %s", counts, strings.Join(append(kept, rule), "; "))
	default:
		r.add(CheckNoise, StatusPass, "%s: %s; %s", counts, strings.Join(kept, "; "), rule)
	}
	return nil
}

// noiseShot is the grain and the edge strength of one gray frame. Grain is the mean standard deviation of the flattest
// fifth of its 8x8 blocks, where texture is least likely to be mistaken for noise. Edge is the mean of the steepest 2% of the
// step between neighbouring 4x4 block means, down and across.
type noiseShot struct {
	grain float64
	edge  float64
	// w and h are the measured frame's size; a frame below minNoiseSide has no grain or edge.
	w, h int
}

// noiseOf measures clip frame j as the render makes it (denoised, or not when denoise is false), cropped to 480x270 at
// the centre after the filter. The output is a one-frame gray y4m, whose header gives the crop's size.
func noiseOf(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip, j int, denoise bool) (noiseShot, error) {
	chain := compile.DenoisedFrames(tl, c, 0, j, 1, denoise, false) + ",crop=w='min(iw,480)':h='min(ih,270)',format=gray"
	file := c.File
	if !filepath.IsAbs(file) {
		file = filepath.Join(tl.Dir, file)
	}
	out, err := ffmpeg.Output(exec.CommandContext(ctx, tools.FFmpeg, "-hide_banner", "-v", "error", "-nostdin", "-i", file, "-an", "-map", "0:v:0",
		"-vf", chain, "-frames:v", "1", "-f", "yuv4mpegpipe", "-"))
	if err != nil {
		return noiseShot{}, fmt.Errorf("failed to measure the noise of clip %s: %w", c.Name(), err)
	}
	head, body, found := bytes.Cut(out, []byte("FRAME\n"))
	var w, h int
	for f := range strings.FieldsSeq(string(head)) {
		if v, ok := strings.CutPrefix(f, "W"); ok {
			w, _ = strconv.Atoi(v)
		}
		if v, ok := strings.CutPrefix(f, "H"); ok {
			h, _ = strconv.Atoi(v)
		}
	}
	if !found || w < 1 || h < 1 || len(body) < w*h {
		return noiseShot{}, fmt.Errorf("failed to measure the noise of clip %s: ffmpeg wrote no complete gray frame", c.Name())
	}
	if w < minNoiseSide || h < minNoiseSide {
		return noiseShot{w: w, h: h}, nil
	}
	pix := body[:w*h]
	var devs []float64
	for y := 0; y+8 <= h; y += 8 {
		for x := 0; x+8 <= w; x += 8 {
			var sum, sq float64
			for yy := y; yy < y+8; yy++ {
				for _, b := range pix[yy*w+x : yy*w+x+8] {
					sum += float64(b)
					sq += float64(b) * float64(b)
				}
			}
			mean := sum / 64
			devs = append(devs, max(0, sq/64-mean*mean))
		}
	}
	slices.Sort(devs)
	flat, total := devs[:max(1, len(devs)/5)], 0.0
	for _, v := range flat {
		total += math.Sqrt(v)
	}
	// Edges are read on 4x4 block means, where grain has averaged out and a real edge has not.
	mw, mh := w/4, h/4
	mean4 := func(x, y int) byte {
		sum := 0
		for yy := 4 * y; yy < 4*y+4; yy++ {
			for _, b := range pix[yy*w+4*x : yy*w+4*x+4] {
				sum += int(b)
			}
		}
		return byte(sum / 16)
	}
	// Both directions count, so a horizontal edge weighs as much as a vertical one.
	var hist [256]int
	for y := 0; y < mh; y++ {
		for x := 0; x < mw; x++ {
			if x > 0 {
				hist[absDiff(mean4(x, y), mean4(x-1, y))]++
			}
			if y > 0 {
				hist[absDiff(mean4(x, y), mean4(x, y-1))]++
			}
		}
	}
	// The edge is the mean of the steepest fiftieth of the steps, so that a few sharp lines still count.
	top, edge := max(1, (mh*(mw-1)+(mh-1)*mw)/50), 0.0
	for left, v := top, 255; left > 0 && v >= 0; v-- {
		n := min(left, hist[v])
		edge += float64(n * v)
		left -= n
	}
	edge /= float64(top)
	return noiseShot{grain: total / float64(len(flat)), edge: edge, w: w, h: h}, nil
}

func absDiff(a, b byte) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
