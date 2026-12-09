package main_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// transitionProject plays, on one track, three one-second clips: red, a dissolve of 12 frames into blue, and a
// 12-frame wipe into green. The picture is 48 frames: the blends are frames 12-23 and 24-35. Red sounds on the
// left channel only and green on the right, as their sound files do.
func transitionProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, v := range map[string]struct{ color, sound string }{
		"red":   {color: "0xff0000", sound: "sin(2*PI*440*t)/8|0"},
		"blue":  {color: "0x0000ff", sound: "0|0"},
		"green": {color: "0x00ff00", sound: "0|sin(2*PI*440*t)/8"},
	} {
		ffmpegRun(t, "-f", "lavfi", "-i", "color=c="+v.color+":s=320x180:r=24:d=2",
			"-f", "lavfi", "-i", "aevalsrc='"+v.sound+"':s=48000:d=2",
			"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "pcm_s16le", filepath.Join(dir, name+".mkv"))
	}
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {red: red.mkv, blue: blue.mkv, green: green.mkv}
tracks:
  - name: main
    kind: video
    clips:
      - {id: red, media: red, in: 0s, out: 1s}
      - {id: blue, media: blue, in: 0s, out: 1s, transition: {kind: dissolve, length: 12f}}
      - {id: green, media: green, in: 0s, out: 1s, transition: {kind: wiperight, length: 12f}}
`)
	return dir
}

func TestTransitions(t *testing.T) {
	dir := transitionProject(t)
	var res struct {
		Output string `json:"output"`
		Frames int    `json:"frames"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	runJSON(t, dir, &res, "render")
	require.Equal(t, 48, res.Frames)
	for _, c := range res.Checks {
		require.Equal(t, "pass", c.Status, c.Name)
	}

	// Halfway through the dissolve the picture is half red and half blue, everywhere.
	for at, want := range map[string][3]int{"11f": {255, 0, 0}, "12f": {255, 0, 0}, "18f": {128, 0, 128}, "23f": {21, 0, 234}} {
		img := stillAt(t, dir, at)
		requireColor(t, img, 20, 90, want[0], want[1], want[2], "left at "+at)
		requireColor(t, img, 300, 90, want[0], want[1], want[2], "right at "+at)
	}
	// The wipe's edge moves right: halfway, green has taken the left half.
	img := stillAt(t, dir, "30f")
	requireColor(t, img, 20, 90, 0, 255, 0, "left half of the wipe")
	requireColor(t, img, 300, 90, 0, 0, 255, "right half of the wipe")
	requireColor(t, stillAt(t, dir, "36f"), 300, 90, 0, 255, 0, "after the wipe")

	// Red's sound fades out across the dissolve and green's fades in across the wipe.
	left, right := samples(t, res.Output), channel(t, res.Output, 1)
	require.InDelta(t, 0.125, peak(left, 0.2, 0.4), 0.01)
	require.InDelta(t, 0.0625, peak(left, 0.74, 0.76), 0.01)
	require.Less(t, peak(left, 1.05, 1.9), 0.005)
	require.Less(t, peak(right, 0.1, 0.95), 0.005)
	require.InDelta(t, 0.0625, peak(right, 1.24, 1.26), 0.01)
	require.InDelta(t, 0.125, peak(right, 1.6, 1.8), 0.01)

	// A range that starts and ends inside blends gives the frames and sound of the whole render there.
	var part outputResult
	runJSON(t, dir, &part, "render", "--range", "18f-30f")
	for _, c := range []struct{ part, whole int }{{part: 0, whole: 18}, {part: 5, whole: 23}, {part: 11, whole: 29}} {
		whole, got := frameAverage(t, res.Output, c.whole), frameAverage(t, part.Output, c.part)
		for i := range whole {
			require.InDelta(t, whole[i], got[i], 6, "frame %d is %v, want %v", c.whole, got, whole)
		}
	}
	l, r := samples(t, part.Output), channel(t, part.Output, 1)
	require.InDelta(t, peak(left, 0.76, 0.8), peak(l, 0.01, 0.05), 0.005)
	require.InDelta(t, peak(right, 1.2, 1.24), peak(r, 0.45, 0.49), 0.005)
}

// channel returns one channel of a file's sound.
func channel(t *testing.T, file string, n int) []float64 {
	t.Helper()
	out := filepath.Join(t.TempDir(), "channel.wav")
	ffmpegRun(t, "-i", file, "-map", "0:a:0", "-af", "pan=mono|c0=c"+string(rune('0'+n)), "-c:a", "pcm_f32le", out)
	return samples(t, out)
}

// frameAverage returns the average color of one frame.
func frameAverage(t *testing.T, file string, n int) [3]int {
	t.Helper()
	raw := ffmpegRun(t, "-i", file, "-vf", "select='eq(n,"+strconv.Itoa(n)+")',scale=1:1", "-frames:v", "1",
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	require.Len(t, raw, 3)
	return [3]int{int(raw[0]), int(raw[1]), int(raw[2])}
}

func TestTransitionDiagnostics(t *testing.T) {
	dir := transitionProject(t)
	head := header + "media: {red: red.mkv}\ntracks:\n  - name: main\n    kind: video\n    clips:\n"
	const clip = "      - {media: red, in: 0s, out: 1s"
	cases := map[string]string{
		"on the first clip":  clip + ", transition: {kind: dissolve, length: 6f}}\n",
		"with at":            clip + "}\n" + clip + ", at: 2s, transition: {kind: dissolve, length: 6f}}\n",
		"unknown kind":       clip + "}\n" + clip + ", transition: {kind: spin, length: 6f}}\n",
		"no length":          clip + "}\n" + clip + ", transition: {kind: dissolve, length: 0f}}\n",
		"longer than a clip": clip + "}\n" + clip + ", transition: {kind: dissolve, length: 25f}}\n",
		"two that overlap": clip + "}\n" + clip + ", transition: {kind: dissolve, length: 18f}}\n" +
			clip + ", transition: {kind: dissolve, length: 12f}}\n",
	}
	for name, clips := range cases {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "edit.dalcy.yaml"), []byte(head+clips), 0o644))
			res := runDalcy(t, dir, "check", "--json")
			require.Equal(t, 1, res.code, "stdout: %s", res.stdout)
			var out struct {
				Diagnostics []struct {
					Code string `json:"code"`
				} `json:"diagnostics"`
			}
			require.NoError(t, json.Unmarshal(res.stderr, &out), "stderr: %s", res.stderr)
			require.Len(t, out.Diagnostics, 1)
			require.Equal(t, "transition", out.Diagnostics[0].Code)
		})
	}
}

// The colour stored in a clear pixel does not show in a dissolve above the first track.
func TestDissolveIgnoresClearColor(t *testing.T) {
	dir := t.TempDir()
	ffmpegRun(t, "-f", "lavfi", "-i", "color=c=white:s=320x180:d=1,format=rgba", "-frames:v", "1", filepath.Join(dir, "white.png"))
	for name, clear := range map[string]string{"black": "black@0", "white": "white@0"} {
		ffmpegRun(t, "-f", "lavfi", "-i", "color=c="+clear+":s=320x180:d=1,format=rgba", "-frames:v", "1",
			filepath.Join(dir, "clear.png"))
		writeProject(t, dir, "edit.dalcy.yaml", header+`media: {clear: clear.png, white: white.png}
tracks:
  - {name: main, kind: video, clips: [{color: "#000000", length: 36f}]}
  - name: over
    kind: video
    clips:
      - {media: clear, length: 24f}
      - {media: white, length: 24f, transition: {kind: dissolve, length: 12f}}
`)
		// Halfway, white is half seen over black.
		requireColor(t, stillAt(t, dir, "18f"), 160, 90, 128, 128, 128, "clear "+name)
		requireColor(t, stillAt(t, dir, "30f"), 160, 90, 255, 255, 255, "after, clear "+name)
	}
}

func TestTransitionLongestLength(t *testing.T) {
	dir := t.TempDir()
	project := func(length string) {
		writeProject(t, dir, "edit.dalcy.yaml", `dalcy: 1
output: {file: out.mp4, size: 320x180, fps: 1}
tracks:
  - name: main
    kind: video
    clips:
      - {color: "#000000", length: 61s}
      - {color: "#ffffff", length: 61s, transition: {kind: dissolve, length: `+length+`}}
`)
	}
	project("60s")
	stillAt(t, dir, "31s")
	project("61s")
	res := runDalcy(t, dir, "check", "--json")
	require.Equal(t, 1, res.code, "stdout: %s", res.stdout)
	require.Contains(t, string(res.stderr), "at most 60 seconds")
}
