package ffmpeg

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os/exec"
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
