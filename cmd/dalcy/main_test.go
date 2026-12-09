package main_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

var dalcy string

func TestMain(m *testing.M) {
	os.Exit(testMain(m))
}

func testMain(m *testing.M) int {
	dir, err := os.MkdirTemp("", "dalcy-test-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	dalcy = filepath.Join(dir, "dalcy")
	if out, err := exec.Command("go", "build", "-o", dalcy, ".").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to build dalcy: %s\n%s", err, out)
		return 1
	}
	return m.Run()
}

type result struct {
	code   int
	stdout []byte
	stderr []byte
}

func runDalcy(t *testing.T, dir string, args ...string) result {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), dalcy, args...)
	cmd.Dir = dir
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		require.NoError(t, err)
	}
	return result{code: cmd.ProcessState.ExitCode(), stdout: stdout, stderr: stderr.data}
}

func writeProject(t *testing.T, dir, name, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
}

const header = `dalcy: 1
output: {file: out.mp4, size: 320x180, fps: 24, video: {crf: 12, preset: veryfast}}
`

// sourceFrame is the 25 fps source frame shown at frame n of its 24 fps conversion: the last source frame whose
// time, rounded to the nearest 24 fps frame, is at or before n.
func sourceFrame(n int) int { return (50*n + 24) / 48 }

func TestRenderCuts(t *testing.T) {
	dir := t.TempDir()
	sources := []source{
		{name: "a.mp4", id: 1, fps: 25, seconds: 6, tone: 440},
		{name: "b.mp4", id: 2, fps: 25, seconds: 6, tone: 1000},
		{name: "c.mp4", id: 3, fps: 25, seconds: 6, tone: 2300},
	}
	for _, s := range sources {
		generate(t, dir, s)
	}
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {a: a.mp4, b: b.mp4, c: c.mp4}
tracks:
  - name: main
    kind: video
    clips:
      - {id: one, media: a, in: 0.5s, out: 2.5s}
      - {id: two, media: b, in: 3.125s, out: 87f}
      - {id: three, media: c, in: 2s, out: 5s}
      - {id: again, media: a, in: 100f, out: 130f}
`)

	res := runDalcy(t, dir, "render", "--json")
	require.Equal(t, 0, res.code, "stderr: %s", res.stderr)
	var rendered struct {
		Output string `json:"output"`
		Graph  string `json:"graph"`
		Script string `json:"script"`
		Frames int    `json:"frames"`
	}
	require.NoError(t, json.Unmarshal(res.stdout, &rendered))

	cuts := []struct {
		clip    source
		in, out int
	}{
		{sources[0], 12, 60},
		{sources[1], 75, 87},
		{sources[2], 48, 120},
		{sources[0], 100, 130},
	}
	var want, tones []int
	for _, c := range cuts {
		for n := c.in; n < c.out; n++ {
			want = append(want, c.clip.id*4096+sourceFrame(n))
			tones = append(tones, c.clip.tone)
		}
	}
	require.Equal(t, len(want), rendered.Frames)

	output := filepath.Join(dir, "out.mp4")
	requireFrames := func(t *testing.T) {
		t.Helper()
		got := barcodes(t, output)
		require.Len(t, got, len(want))
		for n := range want {
			require.Equal(t, want[n], got[n], "output frame %d: clip*4096+source frame", n)
		}
	}
	requireFrames(t)

	sound := samples(t, output)
	require.InDelta(t, len(want)*audioRate/24, len(sound), 1024, "sound length in samples")
	for n, hz := range tones {
		requireTone(t, sound, n, 24, hz, []int{440, 1000, 2300})
	}

	t.Run("render.sh repeats the render", func(t *testing.T) {
		require.FileExists(t, rendered.Graph)
		require.NoError(t, os.Remove(output))
		cmd := exec.CommandContext(t.Context(), "/bin/sh", rendered.Script)
		var stderr limitedBuffer
		cmd.Stderr = &stderr
		require.NoError(t, cmd.Run(), "render.sh failed: %s", stderr.data)
		requireFrames(t)
	})
}

// A clip without sound, one with sound switched off and one whose sound stops early must each keep the following
// clip's sound under its own frames.
func TestRenderSilentSound(t *testing.T) {
	dir := t.TempDir()
	generate(t, dir, source{name: "mute.mp4", id: 1, fps: 24, seconds: 2})
	generate(t, dir, source{name: "tone.mp4", id: 2, fps: 24, seconds: 2, tone: 1000})
	ffmpegRun(t, "-f", "lavfi", "-i", barcodeFilter(source{id: 3, fps: 24, seconds: 2}),
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=0.5",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", filepath.Join(dir, "short.mp4"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {mute: mute.mp4, tone: tone.mp4, short: short.mp4}
tracks:
  - name: main
    kind: video
    clips:
      - {media: mute, in: 0s, out: 1s}
      - {media: tone, in: 0s, out: 1s, audio: false}
      - {media: short, in: 0s, out: 1s}
      - {media: short, in: 1s, out: 2s}
      - {media: tone, in: 0s, out: 1s}
`)
	res := runDalcy(t, dir, "render")
	require.Equal(t, 0, res.code, "stderr: %s", res.stderr)

	require.Len(t, barcodes(t, filepath.Join(dir, "out.mp4")), 120)
	sound := samples(t, filepath.Join(dir, "out.mp4"))
	for n := 1; n < 47; n++ {
		requireSilence(t, sound, n, 24)
	}
	for n := 49; n < 59; n++ {
		requireTone(t, sound, n, 24, 440, nil)
	}
	for n := 61; n < 95; n++ {
		requireSilence(t, sound, n, 24)
	}
	for n := 96; n < 120; n++ {
		requireTone(t, sound, n, 24, 1000, []int{440})
	}
}

// Source frames count from the first video frame, and the sound under that frame is source sample 0, even when the
// file's sound starts before its picture. 40 ms is one 25 fps frame and less than one 24 fps frame.
func TestRenderSoundStartsBeforePicture(t *testing.T) {
	for _, delay := range []string{"0.04", "0.5"} {
		t.Run(delay+"s", func(t *testing.T) {
			dir := t.TempDir()
			ffmpegRun(t, "-itsoffset", delay, "-f", "lavfi", "-i", barcodeFilter(source{id: 1, fps: 25, seconds: 2}),
				"-f", "lavfi", "-i", "aevalsrc='gte(t,"+delay+")*sin(2*PI*1000*t)/8':s=48000:d=2.5",
				"-map", "0:v", "-map", "1:a", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "128k",
				filepath.Join(dir, "late.mp4"))
			writeProject(t, dir, "edit.dalcy.yaml", header+`media: {late: late.mp4}
tracks:
  - name: main
    kind: video
    clips:
      - {media: late, in: 0s, out: 1.5s}
`)
			res := runDalcy(t, dir, "render")
			require.Equal(t, 0, res.code, "stderr: %s", res.stderr)

			got := barcodes(t, filepath.Join(dir, "out.mp4"))
			require.Len(t, got, 36)
			for n := range got {
				require.Equal(t, 4096+sourceFrame(n), got[n], "output frame %d", n)
			}
			sound := samples(t, filepath.Join(dir, "out.mp4"))
			for n := 1; n < 35; n++ {
				requireTone(t, sound, n, 24, 1000, nil)
			}
		})
	}
}

// Sound that runs past the picture must not make a cut past the picture look valid. MP4 records the picture length;
// for Matroska and WebM dalcy measures it from the picture's packets.
func TestCheckSoundLongerThanPicture(t *testing.T) {
	cases := map[string][]string{
		"long.mp4":  {"-c:v", "libx264", "-c:a", "aac"},
		"long.mkv":  {"-c:v", "libx264", "-c:a", "aac"},
		"long.webm": {"-c:v", "libvpx-vp9", "-lossless", "1", "-c:a", "libopus"},
	}
	for name, codecs := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			// 10 frames at 25 fps are 0.4 s, which is 10 frames at 24 fps.
			args := []string{"-f", "lavfi", "-i", barcodeFilter(source{id: 1, fps: 25, seconds: 0.4}),
				"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=1", "-pix_fmt", "yuv420p"}
			ffmpegRun(t, append(append(args, codecs...), filepath.Join(dir, name))...)
			project := func(out string) string {
				return header + `media: {a: ` + name + `}
tracks:
  - name: main
    kind: video
    clips:
      - {media: a, in: 0s, out: ` + out + `}
`
			}

			writeProject(t, dir, "edit.dalcy.yaml", project("11f"))
			res := runDalcy(t, dir, "check", "--json")
			require.Equal(t, 1, res.code, "stderr: %s", res.stderr)
			require.Contains(t, string(res.stderr), `"range"`)

			// The second load reads the cached probe.
			writeProject(t, dir, "edit.dalcy.yaml", project("10f"))
			res = runDalcy(t, dir, "render")
			require.Equal(t, 0, res.code, "stderr: %s", res.stderr)
			got := barcodes(t, filepath.Join(dir, "out.mp4"))
			require.Len(t, got, 10)
			for n := range got {
				require.Equal(t, 4096+sourceFrame(n), got[n], "output frame %d", n)
			}
		})
	}
}

// A measured picture length that ends exactly half way through an output frame keeps that frame, as ffmpeg's fps
// filter does: five 50 fps frames give three at 25 fps. The picture starts 40 ms after the sound, where the same
// length computed from times in seconds comes out a little under 0.1 s.
func TestCheckDelayedPictureHalfFrame(t *testing.T) {
	dir := t.TempDir()
	ffmpegRun(t, "-itsoffset", "0.04", "-f", "lavfi", "-i", barcodeFilter(source{id: 1, fps: 50, seconds: 0.1}),
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=1",
		"-map", "0:v", "-map", "1:a", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac",
		filepath.Join(dir, "half.mkv"))
	project := func(out string) string {
		return `dalcy: 1
output: {file: out.mp4, size: 320x180, fps: 25, video: {crf: 12, preset: veryfast}}
media: {a: half.mkv}
tracks:
  - name: main
    kind: video
    clips:
      - {media: a, in: 0s, out: ` + out + `}
`
	}
	writeProject(t, dir, "edit.dalcy.yaml", project("4f"))
	res := runDalcy(t, dir, "check")
	require.Equal(t, 1, res.code, "stderr: %s", res.stderr)

	writeProject(t, dir, "edit.dalcy.yaml", project("3f"))
	res = runDalcy(t, dir, "render")
	require.Equal(t, 0, res.code, "stderr: %s", res.stderr)
	require.Equal(t, []int{4096, 4098, 4100}, barcodes(t, filepath.Join(dir, "out.mp4")))
}

func TestExitCodes(t *testing.T) {
	dir := t.TempDir()
	generate(t, dir, source{name: "a.mp4", id: 1, fps: 24, seconds: 1, tone: 440})
	clips := `media: {a: a.mp4}
tracks:
  - name: main
    kind: video
    clips:
      - {id: one, media: a, in: 0s, out: 1s}
`
	writeProject(t, dir, "good.yaml", header+clips)
	writeProject(t, dir, "typo.yaml", header+clips+"trnasition: 1\n")
	writeProject(t, dir, "badformat.yaml", `dalcy: 1
output: {file: out.nosuchformat, size: 320x180, fps: 24}
`+clips)

	type diagnostics struct {
		Diagnostics []struct {
			Code string   `json:"code"`
			Line int      `json:"line"`
			Log  string   `json:"log"`
			Tail []string `json:"tail"`
		} `json:"diagnostics"`
	}

	t.Run("check passes", func(t *testing.T) {
		res := runDalcy(t, dir, "check", "-p", "good.yaml", "--json")
		require.Equal(t, 0, res.code, "stderr: %s", res.stderr)
		var out struct {
			Frames int `json:"frames"`
		}
		require.NoError(t, json.Unmarshal(res.stdout, &out))
		require.Equal(t, 24, out.Frames)
	})
	t.Run("project problem", func(t *testing.T) {
		res := runDalcy(t, dir, "check", "-p", "typo.yaml", "--json")
		require.Equal(t, 1, res.code)
		require.Empty(t, res.stdout)
		var out diagnostics
		require.NoError(t, json.Unmarshal(res.stderr, &out))
		require.Len(t, out.Diagnostics, 1)
		require.Equal(t, "unknown_field", out.Diagnostics[0].Code)
		require.Equal(t, 9, out.Diagnostics[0].Line)
	})
	t.Run("ffmpeg failure", func(t *testing.T) {
		res := runDalcy(t, dir, "render", "-p", "badformat.yaml", "--json")
		require.Equal(t, 2, res.code)
		var out diagnostics
		require.NoError(t, json.Unmarshal(res.stderr, &out))
		require.Len(t, out.Diagnostics, 1)
		require.Equal(t, "ffmpeg", out.Diagnostics[0].Code)
		require.NotEmpty(t, out.Diagnostics[0].Tail)
		require.FileExists(t, out.Diagnostics[0].Log)
	})
	t.Run("probe", func(t *testing.T) {
		res := runDalcy(t, dir, "probe", "a.mp4", "--json")
		require.Equal(t, 0, res.code, "stderr: %s", res.stderr)
		var out struct {
			Files []struct {
				Video struct {
					Width int `json:"width"`
				} `json:"video"`
			} `json:"files"`
		}
		require.NoError(t, json.Unmarshal(res.stdout, &out))
		require.Len(t, out.Files, 1)
		require.Equal(t, picWidth, out.Files[0].Video.Width)
	})
}
