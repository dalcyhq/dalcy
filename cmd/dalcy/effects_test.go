package main_test

import (
	"encoding/binary"
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

type verified struct {
	Output string `json:"output"`
	Checks []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"checks"`
}

func requirePass(t *testing.T, res verified) {
	t.Helper()
	require.NotEmpty(t, res.Checks)
	for _, c := range res.Checks {
		require.Equal(t, "pass", c.Status, c.Name)
	}
}

// pixelAt reads one pixel of one frame of a video.
func pixelAt(t *testing.T, file string, frame, x, y int) [3]int {
	t.Helper()
	raw := ffmpegRun(t, "-i", file, "-vf", "select='eq(n,"+strconv.Itoa(frame)+")',format=rgb24", "-frames:v", "1",
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	i := (y*320 + x) * 3
	require.Greater(t, len(raw), i+2)
	return [3]int{int(raw[i]), int(raw[i+1]), int(raw[i+2])}
}

func white(img image.Image, x, y int) bool {
	r, _, _, _ := img.At(x, y).RGBA()
	return r>>8 > 200
}

// movingProject lays one white clip, half the size of the frame, over black for 24 frames with the given effects.
func movingProject(t *testing.T, effects string) string {
	t.Helper()
	dir := t.TempDir()
	writeProject(t, dir, "edit.dalcy.yaml", header+`tracks:
  - {name: main, kind: video, clips: [{color: "#000000", length: 24f}]}
  - name: over
    kind: video
    clips:
      - color: "#ffffff"
        length: 24f
        effects:
`+effects)
	return dir
}

func TestTransform(t *testing.T) {
	// Half size, the picture rests at x 80-240, y 45-135. x moves it 80 pixels in equal steps; y eases out, so half
	// way through it has done three quarters of its 40 pixels.
	dir := movingProject(t, `          - transform:
              scale: 0.5
              x: [{at: 0f, value: 0}, {at: 20f, value: 80}]
              y: [{at: 0f, value: 40}, {at: 20f, value: 0, ease: out}]
`)
	var res verified
	runJSON(t, dir, &res, "render")
	requirePass(t, res)
	var part outputResult
	runJSON(t, dir, &part, "render", "--range", "10f-14f")
	for frame, box := range map[int][2]int{0: {80, 85}, 10: {120, 55}, 22: {160, 45}} {
		left, top := box[0], box[1]
		img := stillAt(t, dir, strconv.Itoa(frame)+"f")
		for _, p := range []struct {
			x, y int
			in   bool
		}{
			{left + 4, top + 4, true}, {left + 156, top + 86, true},
			{left - 4, top + 40, false}, {left + 164, top + 40, false}, {left + 40, top - 4, false},
		} {
			if p.x < 320 && p.y < 180 {
				require.Equal(t, p.in, white(img, p.x, p.y), "frame %d pixel %d,%d", frame, p.x, p.y)
			}
		}
	}
	require.Greater(t, pixelAt(t, res.Output, 10, 124, 59)[0], 200)
	require.Less(t, pixelAt(t, res.Output, 10, 116, 59)[0], 50)
	require.Greater(t, pixelAt(t, part.Output, 0, 124, 59)[0], 200, "the range starts mid-move")
	require.Less(t, pixelAt(t, part.Output, 0, 116, 59)[0], 50, "the range starts mid-move")
}

func TestScaleAndRotateKeys(t *testing.T) {
	// The scale grows from a quarter to a half. Turned a quarter turn, a wide picture is tall.
	dir := movingProject(t, `          - transform:
              scale: [{at: 0f, value: 0.25}, {at: 12f, value: 0.5, ease: hold}]
              rotate: 90
`)
	img := stillAt(t, dir, "6f") // quarter size, turned: 45 wide, 80 tall
	require.True(t, white(img, 160, 54))
	require.False(t, white(img, 190, 90))
	require.False(t, white(img, 160, 40))
	img = stillAt(t, dir, "18f") // half size, turned: 90 wide, 160 tall
	require.True(t, white(img, 190, 90))
	require.True(t, white(img, 160, 14))
	require.False(t, white(img, 220, 90))
}

func TestOpacityAndFades(t *testing.T) {
	dir := movingProject(t, `          - opacity: [{at: 0f, value: 0}, {at: 8f, value: 1}, {at: 16f, value: 1}]
          - fade_out: {length: 8f}
`)
	var res verified
	runJSON(t, dir, &res, "render")
	requirePass(t, res)
	var part outputResult
	runJSON(t, dir, &part, "render", "--range", "4f-20f")
	for frame, want := range map[int]float64{0: 0, 4: 0.5, 12: 1, 19: 0.5, 23: 0} {
		require.InDelta(t, want*255, pixelAt(t, res.Output, frame, 160, 90)[0], 14, "frame %d", frame)
		if frame >= 4 && frame < 20 {
			require.InDelta(t, want*255, pixelAt(t, part.Output, frame-4, 160, 90)[0], 14, "range frame %d", frame)
			requireColor(t, stillAt(t, dir, strconv.Itoa(frame)+"f"), 160, 90, int(want*255), int(want*255), int(want*255), "still")
		}
	}
}

// On the first track a fade is a fade to black, and the black check allows for it.
func TestFadeOnFirstTrack(t *testing.T) {
	dir := t.TempDir()
	ffmpegRun(t, "-f", "lavfi", "-i", "color=c=white:s=320x180:r=24:d=3",
		"-f", "lavfi", "-i", "aevalsrc='sin(2*PI*440*t)/8|sin(2*PI*440*t)/8':s=48000:d=3",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "pcm_s16le", filepath.Join(dir, "a.mkv"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {a: a.mkv}
tracks:
  - name: main
    kind: video
    clips:
      - media: a
        in: 0s
        out: 3s
        effects:
          - fade_in: {length: 1s}
          - fade_out: {length: 1s}
`)
	var res verified
	runJSON(t, dir, &res, "render")
	requirePass(t, res)
	require.Less(t, pixelAt(t, res.Output, 0, 160, 90)[0], 10)
	require.InDelta(t, 128, pixelAt(t, res.Output, 12, 160, 90)[0], 14)
	require.Greater(t, pixelAt(t, res.Output, 36, 160, 90)[0], 240)
	require.Less(t, pixelAt(t, res.Output, 71, 160, 90)[0], 10)
	pcm := samples(t, res.Output)
	require.InDelta(t, 0.0625, peak(pcm, 0.49, 0.51), 0.008)
	require.InDelta(t, 0.125, peak(pcm, 1.4, 1.6), 0.008)
	require.InDelta(t, 0.0625, peak(pcm, 2.49, 2.51), 0.008)
}

// Volume keys move in dB: half way from 0 to -20 dB is -10 dB.
func TestVolumeKeys(t *testing.T) {
	dir := t.TempDir()
	stereoTone(t, filepath.Join(dir, "tone.wav"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {tone: tone.wav}
tracks:
  - {name: main, kind: video, clips: [{color: "#808080", length: 4s}]}
  - name: music
    kind: audio
    clips:
      - media: tone
        in: 1s
        out: 5s
        volume: [{at: 1s, value: 0dB}, {at: 3s, value: -20dB}]
`)
	var res verified
	runJSON(t, dir, &res, "render")
	requirePass(t, res)
	var part outputResult
	runJSON(t, dir, &part, "render", "--range", "2s-3s")
	want := func(db float64) float64 { return 0.125 * math.Pow(10, db/20) }
	pcm, cut := samples(t, res.Output), samples(t, part.Output)
	require.InDelta(t, want(0), peak(pcm, 0.4, 0.6), 0.005)
	require.InDelta(t, want(-10), peak(pcm, 1.995, 2.005), 0.004)
	require.InDelta(t, want(-20), peak(pcm, 3.4, 3.6), 0.002)
	// The first samples of an encoded stream are unreliable, so the range is read a little after its start.
	require.InDelta(t, want(-11), peak(cut, 0.095, 0.105), 0.002, "the range starts mid-ramp")
}

func TestEffectDiagnostics(t *testing.T) {
	dir := t.TempDir()
	stereoTone(t, filepath.Join(dir, "tone.wav"))
	head := header + "media: {tone: tone.wav}\ntracks:\n  - name: main\n    kind: video\n    clips:\n" +
		"      - color: \"#808080\"\n        length: 24f\n        effects: "
	audio := header + "media: {tone: tone.wav}\ntracks:\n  - {name: main, kind: video, clips: [{color: \"#808080\", length: 1s}]}\n" +
		"  - {name: a, kind: audio, clips: [{media: tone, in: 0s, out: 1s, "
	cases := map[string]struct{ project, code string }{
		"unknown effect":        {head + "[{blur: 3}]", "effect"},
		"two effects in a item": {head + "[{opacity: 1, fade_in: {length: 2f}}]", "effect"},
		"effect twice":          {head + "[{opacity: 1}, {opacity: 0}]", "effect"},
		"unknown parameter":     {head + "[{transform: {anchor: 1}}]", "unknown_field"},
		"unknown key field":     {head + "[{opacity: [{at: 0s, value: 1, easing: in}]}]", "unknown_field"},
		"unknown ease":          {head + "[{opacity: [{at: 0s, value: 1, ease: bounce}]}]", "keyframe"},
		"key outside the clip":  {head + "[{opacity: [{at: 25f, value: 1}]}]", "keyframe"},
		"keys out of order":     {head + "[{opacity: [{at: 5f, value: 1}, {at: 5f, value: 0}]}]", "keyframe"},
		"opacity above one":     {head + "[{opacity: 2}]", "invalid"},
		"fade too long":         {head + "[{fade_out: {length: 25f}}]", "effect"},
		"transform on audio":    {audio + "effects: [{opacity: 1}]}]}", "effect"},
		"volume without dB":     {audio + "volume: [{at: 0s, value: -3}]}]}", "invalid"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "edit.dalcy.yaml"), []byte(tc.project+"\n"), 0o644))
			res := runDalcy(t, dir, "check", "--json")
			require.Equal(t, 1, res.code, "stdout: %s", res.stdout)
			var out struct {
				Diagnostics []struct {
					Code string `json:"code"`
					Line int    `json:"line"`
				} `json:"diagnostics"`
			}
			require.NoError(t, json.Unmarshal(res.stderr, &out), "stderr: %s", res.stderr)
			require.Len(t, out.Diagnostics, 1, "stderr: %s", res.stderr)
			require.Equal(t, tc.code, out.Diagnostics[0].Code, "stderr: %s", res.stderr)
			require.Positive(t, out.Diagnostics[0].Line)
		})
	}
}

// A move of one pixel moves the picture's edge by one pixel.
func TestTransformByOnePixel(t *testing.T) {
	dir := movingProject(t, `          - transform: {x: 1, y: 1}
`)
	img := stillAt(t, dir, "0f")
	require.False(t, white(img, 0, 90))
	require.True(t, white(img, 1, 90))
	require.False(t, white(img, 160, 0))
	require.True(t, white(img, 160, 1))
}

// A level held briefly is heard in a full render as in a range that starts on it, also where a frame has fewer
// samples than a volume block normally does.
func TestShortVolumeHold(t *testing.T) {
	for name, tc := range map[string]struct {
		fps, end int
	}{"two frames at 100 fps": {fps: 100, end: 12}, "one frame at 200 fps": {fps: 200, end: 11}} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			stereoTone(t, filepath.Join(dir, "tone.wav"))
			writeProject(t, dir, "edit.dalcy.yaml", `dalcy: 1
output: {file: out.mp4, size: 320x180, fps: `+strconv.Itoa(tc.fps)+`, audio_rate: 8000}
media: {tone: tone.wav}
tracks:
  - {name: main, kind: video, clips: [{color: "#808080", length: 50f}]}
  - name: music
    kind: audio
    clips:
      - media: tone
        in: 0f
        out: 50f
        volume: [{at: 0f, value: -100dB}, {at: 10f, value: 0dB, ease: hold}, {at: `+strconv.Itoa(tc.end)+`f, value: -100dB, ease: hold}]
`)
			var full, part outputResult
			runJSON(t, dir, &full, "render")
			runJSON(t, dir, &part, "render", "--range", "10f-30f")
			loudest := func(file string) float64 {
				raw := ffmpegRun(t, "-i", file, "-map", "0:a:0", "-af", "pan=mono|c0=c0", "-f", "f32le", "-")
				high := 0.0
				for i := 0; i+4 <= len(raw); i += 4 {
					high = max(high, math.Abs(float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i:])))))
				}
				return high
			}
			require.Greater(t, loudest(full.Output), 0.02)
			require.InDelta(t, loudest(full.Output), loudest(part.Output), 0.03)
		})
	}
}
