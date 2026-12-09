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

// PictureMember is one part of what a decoded frame carries that FFmpeg may rebuild its filters over.
type PictureMember struct {
	// Name is how the refusal message and the guide call it.
	Name string
	// Measured is true when a run on a real file changed it and the render lost frames; false when the member is
	// compared as a precaution only.
	Measured bool
	get      func(f *probedFrame) string
}

type probedFrame struct {
	PTSTime        string `json:"pts_time"`
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	PixFmt         string `json:"pix_fmt"`
	ColorSpace     string `json:"color_space"`
	ColorRange     string `json:"color_range"`
	ColorPrimaries string `json:"color_primaries"`
	ColorTransfer  string `json:"color_transfer"`
	ChromaLocation string `json:"chroma_location"`
	SAR            string `json:"sample_aspect_ratio"`
	Interlaced     int    `json:"interlaced_frame"`
	TopFieldFirst  int    `json:"top_field_first"`
	SideData       []struct {
		Type     string  `json:"side_data_type"`
		Rotation float64 `json:"rotation"`
	} `json:"side_data_list"`
}

// PictureMembers is the whole tuple the scan compares on every frame. It holds what FFmpeg's input-change check reads in
// fftools/ffmpeg_filter.c, send_frame (the version in use: format, width, height, colorspace, color_range,
// chroma_location, the display matrix; alpha mode is also read there but ffprobe does not print it, so it is not
// compared), and the other things a frame carries that a version may read: primaries, transfer, pixel aspect ratio and
// field order.
var PictureMembers = []PictureMember{
	{"picture size", true, func(f *probedFrame) string { return fmt.Sprintf("%dx%d", f.Width, f.Height) }},
	{"pixel format", true, func(f *probedFrame) string { return f.PixFmt }},
	{"color matrix", true, func(f *probedFrame) string { return f.ColorSpace }},
	{"color range", true, func(f *probedFrame) string { return f.ColorRange }},
	{"chroma location", true, func(f *probedFrame) string { return f.ChromaLocation }},
	{"color primaries", false, func(f *probedFrame) string { return f.ColorPrimaries }},
	{"color transfer", false, func(f *probedFrame) string { return f.ColorTransfer }},
	{"pixel aspect ratio", false, func(f *probedFrame) string { return f.SAR }},
	{"field order", false, func(f *probedFrame) string {
		return fmt.Sprintf("interlaced %d, top first %d", f.Interlaced, f.TopFieldFirst)
	}},
	{"rotation", false, func(f *probedFrame) string {
		for _, d := range f.SideData {
			if d.Type == "Display Matrix" {
				return fmt.Sprintf("%g", d.Rotation)
			}
		}
		return "0"
	}},
}

// PictureChange scans every decoded frame of the file's first video stream and returns "" when every frame has the
// same value of every member of PictureMembers, or says where the first change is. A change of a measured member makes FFmpeg rebuild the
// filter graph, which restarts the frame counts of the clip's trim, so a change after the clip's end spoils it too. It
// also returns the time of the first changed frame, in seconds. The caller bounds the file's length, and so the number
// of frames scanned.
func (p *Prober) PictureChange(ctx context.Context, path string) (string, float64, error) {
	cmd := exec.CommandContext(ctx, p.tools.FFprobe, "-v", "error", "-select_streams", "v:0", "-show_frames", "-of", "json", path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", 0, fmt.Errorf("failed to scan the frames of %s: %w: %s", path, err, stderr.String())
	}
	var res struct {
		Frames []probedFrame `json:"frames"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return "", 0, fmt.Errorf("failed to read the frames of %s: %w", path, err)
	}
	for i := 1; i < len(res.Frames); i++ {
		for _, m := range PictureMembers {
			if a, b := m.get(&res.Frames[0]), m.get(&res.Frames[i]); a != b {
				at, _ := strconv.ParseFloat(res.Frames[i].PTSTime, 64)
				return fmt.Sprintf("its %s is %q at frame 0 and %q from frame %d", m.Name, a, b, i), at, nil
			}
		}
	}
	return "", 0, nil
}
