package ffmpeg

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
)

// FitFilter is the scale filter that fits a picture into w by h at its own aspect ratio, with even sides and a square
// pixel. The render, and every measure of the size it gives, use this one text.
func FitFilter(w, h int) string {
	return fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2:reset_sar=1", w, h)
}

// Fitted returns the size of the first picture of the file after FitFilter(w, h): the size the render's own scale
// gives, with the file's pixel aspect ratio and rotation as FFmpeg reads them. It decodes one frame.
func (p *Prober) Fitted(ctx context.Context, path string, w, h int) (int, int, error) {
	cmd := exec.CommandContext(ctx, p.tools.FFmpeg, "-hide_banner", "-v", "error", "-nostdin", "-i", path, "-an",
		"-map", "0:v:0", "-vf", FitFilter(w, h), "-frames:v", "1", "-f", "image2pipe", "-c:v", "png", "-")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, fmt.Errorf("failed to fit a frame of %s: %w: %s", path, err, stderr.String())
	}
	// A PNG starts with its 8 byte signature and the IHDR chunk: length, type, then width and height.
	if len(out) < 24 {
		return 0, 0, fmt.Errorf("failed to fit a frame of %s: no picture", path)
	}
	return int(binary.BigEndian.Uint32(out[16:20])), int(binary.BigEndian.Uint32(out[20:24])), nil
}

// PictureChange scans every decoded frame of the file's first video stream and returns "" when every frame has one size and rotation, or says where the first change is: a change makes FFmpeg
// rebuild the filter graph, which restarts the frame counts of the clip's trim, so a change after the clip's end spoils
// it too. It also returns the time of the first changed frame, in seconds. A change of pixel aspect ratio alone
// does not: the scale keeps the size it was set up with. The caller bounds
// the file's length, and so the number of frames scanned.
func (p *Prober) PictureChange(ctx context.Context, path string) (string, float64, error) {
	cmd := exec.CommandContext(ctx, p.tools.FFprobe, "-v", "error", "-select_streams", "v:0", "-show_frames", "-of", "json", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", 0, fmt.Errorf("failed to scan the frames of %s: %w: %s", path, err, stderr.String())
	}
	var res struct {
		Frames []struct {
			PTSTime  string `json:"pts_time"`
			Width    int    `json:"width"`
			Height   int    `json:"height"`
			SideData []struct {
				Type     string  `json:"side_data_type"`
				Rotation float64 `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return "", 0, fmt.Errorf("failed to read the frames of %s: %w", path, err)
	}
	geometry := func(i int) string {
		f := res.Frames[i]
		rot := 0.0
		for _, d := range f.SideData {
			if d.Type == "Display Matrix" {
				rot = d.Rotation
			}
		}
		return fmt.Sprintf("%dx%d, rotation %g", f.Width, f.Height, rot)
	}
	for i := 1; i < len(res.Frames); i++ {
		if geometry(i) != geometry(0) {
			at, _ := strconv.ParseFloat(res.Frames[i].PTSTime, 64)
			return fmt.Sprintf("its picture is %s at frame %d and %s from frame %d", geometry(0), 0, geometry(i), i), at, nil
		}
	}
	return "", 0, nil
}
