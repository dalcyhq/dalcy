package main_test

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// previewProject writes two 25 fps sources and a project that cuts between them: frames 0-48 are source frames
// 12-60 of the first, frames 48-120 are source frames 75-147 of the second.
func previewProject(t *testing.T, size string) string {
	t.Helper()
	dir := t.TempDir()
	generate(t, dir, source{name: "a.mp4", id: 1, fps: 25, seconds: 7, tone: 440})
	generate(t, dir, source{name: "b.mp4", id: 2, fps: 25, seconds: 7, tone: 1000})
	writeProject(t, dir, "edit.dalcy.yaml", `dalcy: 1
output: {file: out.mp4, size: `+size+`, fps: 24, video: {crf: 12, preset: veryfast}}
media: {a: a.mp4, b: b.mp4}
tracks:
  - name: main
    kind: video
    clips:
      - {id: "it's 100%{n}: one", media: a, in: 0.5s, out: 2.5s}
      - {media: b, in: 3.125s, out: 147f}
`)
	return dir
}

func previewFrame(n int) int {
	if n < 48 {
		return 4096 + sourceFrame(12+n)
	}
	return 2*4096 + sourceFrame(75+n-48)
}

type outputResult struct {
	Output      string `json:"output"`
	Frames      int    `json:"frames"`
	Diagnostics []struct {
		Code string `json:"code"`
	} `json:"diagnostics"`
}

func runJSON(t *testing.T, dir string, into any, args ...string) {
	t.Helper()
	res := runDalcy(t, dir, append(args, "--json")...)
	require.Equal(t, 0, res.code, "stderr: %s", res.stderr)
	require.NoError(t, json.Unmarshal(res.stdout, into))
}

func readPNG(t *testing.T, file string) image.Image {
	t.Helper()
	f, err := os.Open(file)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	img, err := png.Decode(f)
	require.NoError(t, err)
	return img
}

// barcodeIn reads the barcode of a picture that fills the width×height rectangle at (x, y).
func barcodeIn(img image.Image, x, y, width, height int) int {
	value := 0
	for bit := range barcodeBits {
		px := x + (2*bit+1)*width/(2*barcodeBits)
		gray := color.GrayModel.Convert(img.At(px, y+height/2)).(color.Gray)
		if gray.Y > 127 {
			value |= 1 << bit
		}
	}
	return value
}

func TestRenderRange(t *testing.T) {
	dir := previewProject(t, "320x180")
	var full outputResult
	runJSON(t, dir, &full, "render")
	graph, err := os.ReadFile(filepath.Join(dir, ".dalcy", "graph.txt"))
	require.NoError(t, err)
	before, err := os.Stat(full.Output)
	require.NoError(t, err)

	var part outputResult
	runJSON(t, dir, &part, "render", "--range", "1s-3.5s")
	require.NotEqual(t, full.Output, part.Output)
	require.Equal(t, 60, part.Frames)
	got := barcodes(t, part.Output)
	require.Len(t, got, 60)
	for i := range got {
		require.Equal(t, previewFrame(24+i), got[i], "frame %d of the range", i)
	}
	sound := samples(t, part.Output)
	for i := range 60 {
		hz := 440
		if 24+i >= 48 {
			hz = 1000
		}
		requireTone(t, sound, i, 24, hz, []int{440, 1000})
	}

	// A preview leaves the full render and its graph alone.
	after, err := os.Stat(full.Output)
	require.NoError(t, err)
	require.Equal(t, before.ModTime(), after.ModTime())
	unchanged, err := os.ReadFile(filepath.Join(dir, ".dalcy", "graph.txt"))
	require.NoError(t, err)
	require.Equal(t, string(graph), string(unchanged))

	t.Run("off the frame grid", func(t *testing.T) {
		var res outputResult
		runJSON(t, dir, &res, "render", "--range", "0.01s-1s")
		require.Len(t, res.Diagnostics, 1)
		require.Equal(t, "off_grid", res.Diagnostics[0].Code)
		require.Equal(t, 24, res.Frames)
	})
	t.Run("rejected", func(t *testing.T) {
		for _, args := range [][]string{
			{"render", "--range", "4s-6s"},
			{"render", "--range", "2s-2s"},
			{"render", "--range", "2s"},
			{"still", "--at", "5s"},
			{"still"},
		} {
			res := runDalcy(t, dir, args...)
			require.Equal(t, 1, res.code, "%v: %s", args, res.stderr)
		}
	})
}

func TestRenderDraft(t *testing.T) {
	dir := previewProject(t, "1280x720")
	var draft outputResult
	runJSON(t, dir, &draft, "render", "--draft", "--range", "1s-2s")
	require.NoFileExists(t, filepath.Join(dir, "out.mp4"))

	var probed struct {
		Files []struct {
			Video struct {
				Width  int `json:"width"`
				Height int `json:"height"`
				Frames int `json:"frames"`
			} `json:"video"`
		} `json:"files"`
	}
	runJSON(t, dir, &probed, "probe", draft.Output)
	require.Len(t, probed.Files, 1)
	require.Equal(t, 480, probed.Files[0].Video.Height)
	require.Equal(t, 854, probed.Files[0].Video.Width)
	require.Equal(t, 24, probed.Files[0].Video.Frames)
}

func TestStill(t *testing.T) {
	dir := previewProject(t, "320x180")
	for _, frame := range []int{0, 47, 48, 119} {
		var still outputResult
		runJSON(t, dir, &still, "still", "--at", strconv.Itoa(frame)+"f")
		img := readPNG(t, still.Output)
		require.Equal(t, image.Pt(picWidth, picHeight), img.Bounds().Size())
		require.Equal(t, previewFrame(frame), barcodeIn(img, 0, 0, picWidth, picHeight), "still at frame %d", frame)
	}
}

type sheetOutput struct {
	Output string `json:"output"`
	Tiles  []struct {
		Seconds float64 `json:"time_s"`
		Frame   int     `json:"frame"`
		Clip    string  `json:"clip"`
	} `json:"tiles"`
}

// Sheet geometry for a 16:9 picture: 480×270 stills, each above a 32 line label, 4 pixels apart and from the edge.
const (
	tileW, tileH, labelH, gap = 480, 270, 32, 4
)

func tileOrigin(i, columns int) (int, int) {
	return gap + (i%columns)*(tileW+gap), gap + (i/columns)*(tileH+labelH+gap)
}

// requireLabel checks that text was drawn in the strip under a still.
func requireLabel(t *testing.T, img image.Image, x, y int) {
	t.Helper()
	for dy := tileH; dy < tileH+labelH; dy++ {
		for dx := range tileW / 2 {
			if color.GrayModel.Convert(img.At(x+dx, y+dy)).(color.Gray).Y > 180 {
				return
			}
		}
	}
	require.Fail(t, "no label under the still", "still at %d,%d", x, y)
}

func TestSheetOfTimeline(t *testing.T) {
	dir := previewProject(t, "320x180")
	var sheet sheetOutput
	runJSON(t, dir, &sheet, "sheet")
	require.Len(t, sheet.Tiles, 5)
	img := readPNG(t, sheet.Output)
	for i, tile := range sheet.Tiles {
		require.Equal(t, 24*i, tile.Frame)
		require.InDelta(t, float64(i), tile.Seconds, 1e-9)
		want := "it's 100%{n}: one"
		if i >= 2 {
			want = "tracks[0].clips[1]"
		}
		require.Equal(t, want, tile.Clip)
		x, y := tileOrigin(i, 3)
		require.Equal(t, previewFrame(24*i), barcodeIn(img, x, y, tileW, tileH), "still %d", i)
		requireLabel(t, img, x, y)
	}
}

func TestSheetOfFile(t *testing.T) {
	dir := t.TempDir()
	generate(t, dir, source{name: "raw.mp4", id: 3, fps: 25, seconds: 3.5})
	var sheet sheetOutput
	runJSON(t, dir, &sheet, "sheet", "raw.mp4")
	require.Len(t, sheet.Tiles, 4)
	img := readPNG(t, sheet.Output)
	for i := range sheet.Tiles {
		x, y := tileOrigin(i, 2)
		require.Equal(t, 3*4096+25*i, barcodeIn(img, x, y, tileW, tileH), "still %d", i)
		requireLabel(t, img, x, y)
	}
}

// A picture with fewer than one frame a second stays on screen across several stills. At 5/12 fps the frames start
// at 0, 2.4 and 4.8 s, so the stills at 2 and 4 s still show the earlier frame.
func TestSheetOfSparseFile(t *testing.T) {
	cases := []struct {
		rate, seconds string
		frames        []int
	}{
		{rate: "1/2", seconds: "6", frames: []int{0, 0, 1, 1, 2, 2}},
		{rate: "5/12", seconds: "7.2", frames: []int{0, 0, 0, 1, 1, 2, 2, 2}},
	}
	for _, tc := range cases {
		t.Run(tc.rate, func(t *testing.T) {
			dir := t.TempDir()
			filter := strings.Replace(barcodeFilter(source{id: 3, fps: 1, seconds: 1}), "r=1:d=1", "r="+tc.rate+":d="+tc.seconds, 1)
			ffmpegRun(t, "-f", "lavfi", "-i", filter, "-c:v", "libx264", "-pix_fmt", "yuv420p", filepath.Join(dir, "slow.mp4"))
			var sheet sheetOutput
			runJSON(t, dir, &sheet, "sheet", "slow.mp4")
			require.Len(t, sheet.Tiles, len(tc.frames))
			img := readPNG(t, sheet.Output)
			for i, frame := range tc.frames {
				require.InDelta(t, float64(i), sheet.Tiles[i].Seconds, 1e-9)
				x, y := tileOrigin(i, 3)
				require.Equal(t, 3*4096+frame, barcodeIn(img, x, y, tileW, tileH), "still at %d s", i)
			}
		})
	}
}

// Sound that runs past the picture must not add stills where there is no picture.
func TestSheetOfFileWithLongerSound(t *testing.T) {
	dir := t.TempDir()
	ffmpegRun(t, "-f", "lavfi", "-i", barcodeFilter(source{id: 1, fps: 25, seconds: 1.4}),
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=5",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", filepath.Join(dir, "long.mkv"))
	var sheet sheetOutput
	runJSON(t, dir, &sheet, "sheet", "long.mkv")
	require.Len(t, sheet.Tiles, 2)
	img := readPNG(t, sheet.Output)
	for i := range sheet.Tiles {
		x, y := tileOrigin(i, 2)
		require.Equal(t, 4096+25*i, barcodeIn(img, x, y, tileW, tileH), "still %d", i)
	}
}

func TestGraph(t *testing.T) {
	dir := previewProject(t, "320x180")
	var out struct {
		Command []string `json:"command"`
		Graph   string   `json:"graph"`
	}
	runJSON(t, dir, &out, "graph")
	require.Contains(t, out.Command, "-/filter_complex")
	require.Contains(t, out.Graph, "trim=start_frame=75:end_frame=147")
	require.NoFileExists(t, filepath.Join(dir, "out.mp4"))
	require.NoFileExists(t, filepath.Join(dir, ".dalcy", "graph.txt"))
}
