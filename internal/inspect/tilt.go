package inspect

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"math"
	"os/exec"
	"slices"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

// Tilt estimates clockwise roll in degrees and gives a reason to skip when the frames disagree or give little evidence.
func Tilt(ctx context.Context, tools ffmpeg.Tools, file string, from, fps float64, frames int, water bool) (float64, float64, string, error) {
	if frames < 3 || float64(frames)/fps < 0.5 {
		return 0, 0, "clip too short to judge tilt", nil
	}
	samples := min(5, frames)
	var angles []float64
	var total float64
	for i := range samples {
		index := (2*i + 1) * frames / (2 * samples)
		at := from + float64(index)/fps
		// Input seek reads source frames before conversion to project FPS.
		// In a short trim those seeks can repeatedly land on a frame the trim never shows.
		cmd := exec.CommandContext(ctx, tools.FFmpeg, "-v", "error", "-nostdin", "-threads", "2",
			"-ss", fmt.Sprintf("%.6f", at), "-i", file, "-map", "0:v:0",
			"-filter_threads", "1", "-vf", ffmpeg.FitFilter(480, 480)+",format=gray",
			"-frames:v", "1", "-threads", "1", "-c:v", "png", "-f", "image2pipe", "-")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		data, err := ffmpeg.Output(cmd)
		if err != nil {
			return 0, 0, "", fmt.Errorf("read frame at %.3fs: %w: %s", at, err, stderr.String())
		}
		if len(data) == 0 {
			continue
		}
		frame, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return 0, 0, "", err
		}
		gray, ok := frame.(*image.Gray)
		if !ok {
			return 0, 0, "", fmt.Errorf("expected an 8-bit gray frame at %.3fs", at)
		}
		angle, strength := lineTilt(gray, water)
		if strength >= 0.16 {
			angles = append(angles, angle)
			total += strength
		}
	}
	if len(angles) < 3 {
		return 0, 0, "no level line found", nil
	}
	slices.Sort(angles)
	angle := angles[len(angles)/2]
	for _, a := range angles {
		if math.Abs(a-angle) > 0.75 {
			return angle, 0, "tilt changes during the clip", nil
		}
	}
	confidence := min(1, 2*total/float64(samples))
	if math.Abs(angle) > 8 {
		return angle, confidence, "angle too large, likely deliberate", nil
	}
	if confidence < 0.3 {
		return angle, confidence, "no level line found", nil
	}
	return angle, confidence, "", nil
}

func lineTilt(img *image.Gray, water bool) (float64, float64) {
	type edge struct {
		x, y float64
		bank int
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	n := w + h
	var edges []edge
	// Ignore the outer tenth of the picture, where letterboxing and input borders can dominate.
	for y := max(2, h/10); y < h-max(2, h/10); y++ {
		for x := max(2, w/10); x < w-max(2, w/10); x++ {
			i := y*img.Stride + x
			dx := absPixelDiff(img.Pix[i+2], img.Pix[i-2])
			split := int(img.Pix[i-2*img.Stride]) - int(img.Pix[i+2*img.Stride])
			dy := max(split, -split)
			if water && dy >= 8 && dy >= 2*dx {
				bank := 0
				if split < 0 {
					bank = 2 * n
				}
				edges = append(edges, edge{float64(y), -float64(x), bank})
			}
			if !water && dx >= 25 && dx >= 3*dy {
				edges = append(edges, edge{float64(x), float64(y), 0})
			}
		}
	}

	// Parallel edge pixels meet in one distance bin at their line's angle.
	// Square the votes above a minimum line length to favor long edges over texture.
	const span, steps = 16, 4
	var scores [2*span*steps + 1]float64
	bins := make([]int, 4*n)
	best := 0
	for i := range scores {
		clear(bins)
		a := float64(i-span*steps) / steps * math.Pi / 180
		s, c := math.Sincos(a)
		for _, e := range edges {
			bins[e.bank+n+int(math.Round(e.x*c+e.y*s))]++
		}
		for _, votes := range bins {
			if water && votes >= w/2 {
				// A water horizon is one long boundary with a consistent light side.
				scores[i] = max(scores[i], float64(votes*votes))
			}
			if !water && votes > 16 {
				scores[i] += float64((votes - 16) * (votes - 16))
			}
		}
		if scores[i] > scores[best] {
			best = i
		}
	}
	angle := float64(best-span*steps) / steps
	if scores[best] == 0 {
		return angle, 0
	}
	var next float64
	for i, score := range scores {
		if math.Abs(float64(i-best)) >= steps*2 {
			next = max(next, score)
		}
	}
	return angle, 1 - next/scores[best]
}

func absPixelDiff(a, b byte) int { return max(int(a)-int(b), int(b)-int(a)) }
