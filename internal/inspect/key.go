package inspect

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// A key that clears less than minCleared of the picture found nothing to key, and one that clears more than maxCleared
// removed the shot.
const (
	minCleared = 0.02
	maxCleared = 0.98
)

// checkKeys warns about a keyed clip whose key clears almost nothing or almost everything at its first, middle or last
// frame. The share is measured on the clip's source frames through the filters the render used, so it holds whatever is
// laid over or under the clip. The result of a key is in the picture and the sheet; this says when it is not what a key
// is for.
func (r *Report) checkKeys(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	keyed, odd := 0, []string{}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if c.Key == nil {
				continue
			}
			frames := shown(tl, c)
			if len(frames) == 0 {
				continue // the program cuts the whole clip
			}
			keyed++
			var shares []string
			bad := false
			for _, j := range frames {
				share, err := clearedShare(ctx, tools, tl, c, j)
				if err != nil {
					return err
				}
				shares = append(shares, fmt.Sprintf("%.0f%%", share*100))
				bad = bad || share < minCleared || share > maxCleared
			}
			if bad {
				odd = append(odd, fmt.Sprintf("clip %s clears %s of the picture at its first, middle and last frame",
					c.Name(), strings.Join(shares, ", ")))
			}
		}
	}
	switch {
	case keyed == 0:
	case len(odd) > 0:
		r.add(CheckKeyCoverage, StatusWarn, "%s; a key should clear part of the picture, between %.0f%% and %.0f%%",
			strings.Join(odd, "; "), minCleared*100, maxCleared*100)
	default:
		r.add(CheckKeyCoverage, StatusPass, "every key clears between %.0f%% and %.0f%% of the picture", minCleared*100, maxCleared*100)
	}
	return nil
}

// shown returns the first, middle and last frame of clip c that the program still shows, as frames of the clip. A
// range cut can remove any part of the clip, and the frames it removes do not count.
func shown(tl *project.Timeline, c *project.PlacedClip) []int {
	parts := shownParts(tl, c)
	total := 0
	for _, p := range parts {
		total += p.n
	}
	if total == 0 {
		return nil
	}
	// nth returns the nth shown frame of the clip.
	nth := func(n int) int {
		for _, p := range parts {
			if n < p.n {
				return p.from + n
			}
			n -= p.n
		}
		return 0
	}
	return []int{nth(0), nth(total / 2), nth(total - 1)}
}

// shownPart is a run of n clip frames, from clip frame from, that the program shows.
type shownPart struct{ from, n int }

// shownParts returns the runs of clip c's frames that the program still shows, in order.
func shownParts(tl *project.Timeline, c *project.PlacedClip) []shownPart {
	var parts []shownPart
	for _, g := range tl.Segments() {
		from, to := max(g.From, c.Start), min(g.To, c.End())
		if to > from {
			parts = append(parts, shownPart{from - c.Start, to - from})
		}
	}
	return parts
}

// clearedShare returns how much of the picture the key of clip c clears at its frame j, from 0 to 1: the mean of the
// alpha the key makes, taken from 1.
func clearedShare(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip, j int) (float64, error) {
	out, err := sourceFrame(ctx, tools, tl, c, j, compile.KeyFilters(c.Key)+",alphaextract,format=gray")
	if err != nil {
		return 0, err
	}
	var sum int
	for _, b := range out {
		sum += int(b)
	}
	return 1 - float64(sum)/float64(255*len(out)), nil
}

// sourceFrame decodes frame j of clip c at the output size, through the filter text `then`, and returns its raw bytes.
func sourceFrame(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip, j int, then string) ([]byte, error) {
	return sourceOutput(ctx, tools, tl, c, j, then, nil, "-f", "rawvideo")
}

// sourceOutput is sourceFrame written with the given output arguments, such as a picture format that carries its size.
// inputs opens the files `then` reads besides the clip, which is input 0, such as a matte. ffmpeg runs in the project
// directory, as in the render, so their names are relative to it.
func sourceOutput(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, c *project.PlacedClip, j int, then string, inputs []string, format ...string) ([]byte, error) {
	frame := c.In + j
	if c.Retime != nil {
		first, _ := c.Retime.SourceFrames(j, j+1)
		frame = c.In + first
	}
	chain := fmt.Sprintf("setpts=PTS-STARTPTS,fps=%d,trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,"+
		"scale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2:reset_sar=1,%s",
		tl.FPS, frame, frame+1, tl.Width, tl.Height, then)
	args := append([]string{"-hide_banner", "-v", "error", "-nostdin", "-i", compile.FileArg(c.File)}, inputs...)
	args = append(args, "-filter_complex", "[0:v:0]"+chain+"[out]", "-map", "[out]", "-frames:v", "1")
	cmd := exec.CommandContext(ctx, tools.FFmpeg, append(append(args, format...), "-")...)
	cmd.Dir = tl.Dir
	out, err := ffmpeg.Output(cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to measure clip %s: %w", c.Name(), err)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("failed to measure clip %s: ffmpeg wrote no frame", c.Name())
	}
	return out, nil
}
