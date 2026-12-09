package main_test

import (
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// writeImage writes a 320×180 PNG that is transparent except for a green square in its top left corner.
func writeImage(t *testing.T, file string) {
	t.Helper()
	ffmpegRun(t, "-f", "lavfi", "-i", "color=c=black@0:s=320x180:d=1,format=rgba,"+
		"drawbox=x=0:y=0:w=64:h=64:c=0x00ff00:t=fill:replace=1", "-frames:v", "1", file)
}

// requireColor compares one pixel with an RGB color, allowing for the lossy encode.
func requireColor(t *testing.T, img image.Image, x, y int, r, g, b int, msg string) {
	t.Helper()
	pr, pg, pb, _ := img.At(x, y).RGBA()
	got := []int{int(pr >> 8), int(pg >> 8), int(pb >> 8)}
	for i, want := range []int{r, g, b} {
		require.InDelta(t, want, got[i], 16, "%s: pixel %d,%d is %v, want %d %d %d", msg, x, y, got, r, g, b)
	}
}

// stereoTone writes a 440 Hz tone with both channels peaking at 1/8 of full scale. The channels are given
// separately because ffmpeg lowers a mono source by 3 dB when it copies it to both.
func stereoTone(t *testing.T, file string) {
	t.Helper()
	ffmpegRun(t, "-f", "lavfi", "-i", "aevalsrc='sin(2*PI*440*t)/8|sin(2*PI*440*t)/8':s=48000:d=6", file)
}

// peak returns the largest sample, where 1 is full scale, in the given range of seconds.
func peak(pcm []float64, from, to float64) float64 {
	high := 0.0
	for _, s := range pcm[int(from*48000):int(to*48000)] {
		high = max(high, math.Abs(s))
	}
	return high
}

// tracksProject composes, in timeline seconds:
//
//	main:   red 0-1, gap 1-2, blue 2-3
//	over:   a corner logo 0.5-2.5
//	music:  a tone 0.5-4.5 at -6 dB, past the end of the picture
func tracksProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeImage(t, filepath.Join(dir, "logo.png"))
	stereoTone(t, filepath.Join(dir, "tone.wav"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {logo: logo.png, tone: tone.wav}
tracks:
  - name: main
    kind: video
    clips:
      - {id: red, color: "#ff0000", length: 1s}
      - {id: blue, color: "#0000ff", length: 1s, at: 2s}
  - name: over
    kind: video
    clips:
      - {id: logo, media: logo, length: 2s, at: 0.5s}
  - name: music
    kind: audio
    clips:
      - {id: music, media: tone, in: 0s, out: 4s, at: 0.5s, volume: -6dB}
`)
	return dir
}

func TestTracks(t *testing.T) {
	dir := tracksProject(t)
	var res struct {
		Output string `json:"output"`
		Frames int    `json:"frames"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	runJSON(t, dir, &res, "render")
	require.Equal(t, 72, res.Frames)
	require.Len(t, res.Checks, 7)
	for _, c := range res.Checks {
		require.Equal(t, "pass", c.Status, c.Name)
	}

	// In the corner the logo covers what is below it while it plays; elsewhere the first track shows.
	for _, tc := range []struct {
		at             string
		corner, middle [3]int
	}{
		{at: "6f", corner: [3]int{255, 0, 0}, middle: [3]int{255, 0, 0}},
		{at: "18f", corner: [3]int{0, 255, 0}, middle: [3]int{255, 0, 0}},
		{at: "36f", corner: [3]int{0, 255, 0}, middle: [3]int{0, 0, 0}},
		{at: "66f", corner: [3]int{0, 0, 255}, middle: [3]int{0, 0, 255}},
	} {
		var still outputResult
		runJSON(t, dir, &still, "still", "--at", tc.at)
		img := readPNG(t, still.Output)
		requireColor(t, img, 20, 20, tc.corner[0], tc.corner[1], tc.corner[2], "corner at "+tc.at)
		requireColor(t, img, 160, 90, tc.middle[0], tc.middle[1], tc.middle[2], "middle at "+tc.at)
	}

	// The tone plays at half its level (-6 dB) from 0.5 s to 4.5 s, a second past the picture.
	pcm := samples(t, res.Output)
	require.InDelta(t, 4.5*48000, len(pcm), 2048)
	require.Less(t, peak(pcm, 0, 0.45), 0.005)
	for _, at := range []float64{0.6, 2, 3.5, 4.3} {
		require.InDelta(t, 0.125/2, peak(pcm, at, at+0.1), 0.01, "at %gs", at)
	}

	t.Run("range inside a gap", func(t *testing.T) {
		var res outputResult
		runJSON(t, dir, &res, "render", "--range", "1s-2s")
		pcm := samples(t, res.Output)
		require.InDelta(t, 48000, len(pcm), 2048)
		require.InDelta(t, 0.125/2, peak(pcm, 0.1, 0.9), 0.01)
	})
}

// Two tracks that sound together are added, not averaged.
func TestMixKeepsLevels(t *testing.T) {
	dir := t.TempDir()
	stereoTone(t, filepath.Join(dir, "tone.wav"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {tone: tone.wav}
tracks:
  - {name: main, kind: video, clips: [{color: "#808080", length: 1s}]}
  - {name: a, kind: audio, clips: [{media: tone, in: 0s, out: 1s}]}
  - {name: b, kind: audio, clips: [{media: tone, in: 0s, out: 1s}]}
`)
	var res outputResult
	runJSON(t, dir, &res, "render")
	require.InDelta(t, 0.25, peak(samples(t, res.Output), 0.2, 0.8), 0.02)
}

func TestTrackDiagnostics(t *testing.T) {
	dir := t.TempDir()
	writeImage(t, filepath.Join(dir, "logo.png"))
	cases := map[string]struct{ tracks, code string }{
		"audio track first": {tracks: `  - {name: a, kind: audio, clips: [{media: logo, in: 0s, out: 1s}]}`, code: "invalid"},
		"image on an audio track": {tracks: `  - {name: v, kind: video, clips: [{media: logo, length: 1s}]}
  - {name: a, kind: audio, clips: [{media: logo, length: 1s}]}`, code: "invalid"},
		"volume on an image": {tracks: `  - {name: v, kind: video, clips: [{media: logo, length: 1s, volume: -6dB}]}`, code: "invalid"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "edit.dalcy.yaml"),
				[]byte(header+"media: {logo: logo.png}\ntracks:\n"+tc.tracks+"\n"), 0o644))
			res := runDalcy(t, dir, "check", "--json")
			require.Equal(t, 1, res.code, "stdout: %s", res.stdout)
			var out struct {
				Diagnostics []struct {
					Code string `json:"code"`
				} `json:"diagnostics"`
			}
			require.NoError(t, json.Unmarshal(res.stderr, &out), "stderr: %s", res.stderr)
			require.NotEmpty(t, out.Diagnostics)
			require.Equal(t, tc.code, out.Diagnostics[0].Code)
		})
	}
}

func stillAt(t *testing.T, dir, at string) image.Image {
	t.Helper()
	var res outputResult
	runJSON(t, dir, &res, "still", "--at", at)
	return readPNG(t, res.Output)
}

// Every frame of a short upper clip is on screen in a full render, as it is in a still or a range.
func TestUpperClipKeepsItsFrames(t *testing.T) {
	dir := t.TempDir()
	writeProject(t, dir, "edit.dalcy.yaml", header+`tracks:
  - {name: main, kind: video, clips: [{color: "#ff0000", length: 24f}]}
  - name: over
    kind: video
    clips:
      - {color: "#0000ff", length: 4f, at: 1f}
      - {color: "#00ff00", length: 4f, at: 7f}
      - {color: "#ffffff", length: 4f, at: 13f}
`)
	// shown names the color of a frame by its brightest channels.
	shown := func(rgb []byte) string {
		name := ""
		for i, c := range "rgb" {
			if rgb[i] > 128 {
				name += string(c)
			}
		}
		return name
	}
	frames := func(file string) []string {
		raw := ffmpegRun(t, "-i", file, "-vf", "scale=1:1", "-f", "rawvideo", "-pix_fmt", "rgb24", "-")
		var out []string
		for i := 0; i+3 <= len(raw); i += 3 {
			out = append(out, shown(raw[i:i+3]))
		}
		return out
	}
	want := make([]string, 24)
	for i := range want {
		want[i] = "r"
	}
	for from, color := range map[int]string{1: "b", 7: "g", 13: "rgb"} {
		for i := from; i < from+4; i++ {
			want[i] = color
		}
	}
	var res, part outputResult
	runJSON(t, dir, &res, "render")
	require.Equal(t, want, frames(res.Output))
	runJSON(t, dir, &part, "render", "--range", "4f-17f")
	require.Equal(t, want[4:17], frames(part.Output))
	for _, at := range []string{"4f", "10f", "16f"} {
		requireColor(t, stillAt(t, dir, at), 160, 90, map[string]int{"16f": 255}[at],
			map[string]int{"10f": 255, "16f": 255}[at], map[string]int{"4f": 255, "16f": 255}[at], at)
	}
}

// On an audio track the source range is a range of the sound: sound before the file's first picture plays, and the
// silence check reads the same range.
func TestAudioTrackBeforeFirstPicture(t *testing.T) {
	dir := t.TempDir()
	ffmpegRun(t, "-itsoffset", "0.5", "-f", "lavfi", "-i", "color=c=white:s=320x180:r=24:d=1",
		"-f", "lavfi", "-i", "aevalsrc='lt(t,0.4)*sin(2*PI*440*t)/8|lt(t,0.4)*sin(2*PI*440*t)/8':s=48000:d=1.5",
		"-map", "0:v", "-map", "1:a", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", filepath.Join(dir, "a.mp4"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {a: a.mp4}
tracks:
  - {name: main, kind: video, clips: [{color: "#808080", length: 1s}]}
  - {name: sound, kind: audio, clips: [{media: a, in: 0s, out: 1s}]}
`)
	var res struct {
		Output string `json:"output"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	runJSON(t, dir, &res, "render")
	pcm := samples(t, res.Output)
	require.InDelta(t, 0.125, peak(pcm, 0.1, 0.3), 0.02)
	require.Less(t, peak(pcm, 0.5, 0.95), 0.005)
	for _, c := range res.Checks {
		require.Equal(t, "pass", c.Status, c.Name)
	}
}
