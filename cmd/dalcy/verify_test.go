package main_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type checks struct {
	Pass   bool `json:"pass"`
	Checks []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"checks"`
}

// problems returns the codes of the diagnostics of a failed command.
func problems(t *testing.T, res result) []string {
	t.Helper()
	var out struct {
		Diagnostics []struct {
			Code string `json:"code"`
		} `json:"diagnostics"`
	}
	require.NoError(t, json.Unmarshal(res.stderr, &out), "stderr: %s", res.stderr)
	var codes []string
	for _, d := range out.Diagnostics {
		codes = append(codes, d.Code)
	}
	return codes
}

// picture writes a 320×180, 24 fps file with a tone, from a lavfi picture source.
func picture(t *testing.T, file, lavfi, sound string) {
	t.Helper()
	ffmpegRun(t, "-f", "lavfi", "-i", lavfi, "-f", "lavfi", "-i", sound,
		"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ar", "48000", "-ac", "2", file)
}

const tone = "sine=frequency=440:sample_rate=48000:duration=2"

// verifyProject cuts from a white picture to a mid grey one after one second.
func verifyProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	picture(t, filepath.Join(dir, "a.mp4"), "color=c=white:s=320x180:r=24:d=2", tone)
	picture(t, filepath.Join(dir, "b.mp4"), "color=c=0x404040:s=320x180:r=24:d=2", tone)
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {a: a.mp4, b: b.mp4}
tracks:
  - name: main
    kind: video
    clips:
      - {id: one, media: a, in: 0s, out: 1s}
      - {id: two, media: b, in: 0s, out: 1s}
`)
	return dir
}

func TestRenderWritesReportAndSheet(t *testing.T) {
	dir := verifyProject(t)
	var res struct {
		VerifyReport string `json:"verify_report"`
		Sheet        string `json:"sheet"`
	}
	runJSON(t, dir, &res, "render")
	require.Equal(t, filepath.Join(dir, "out.verify.json"), res.VerifyReport)
	require.Equal(t, filepath.Join(dir, "out.sheet.png"), res.Sheet)

	var report checks
	b, err := os.ReadFile(res.VerifyReport)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(b, &report))
	require.True(t, report.Pass)
	require.Len(t, report.Checks, 7)
	for _, c := range report.Checks {
		require.Equal(t, "pass", c.Status, c.Name)
	}
	require.Equal(t, 2*(tileW+gap)+gap, readPNG(t, res.Sheet).Bounds().Dx())

	t.Run("truncated copy", func(t *testing.T) {
		ffmpegRun(t, "-i", filepath.Join(dir, "out.mp4"), "-t", "1.5", "-c", "copy", filepath.Join(dir, "short.mp4"))
		res := runDalcy(t, dir, "verify", "short.mp4", "--json")
		require.Equal(t, 3, res.code)
		require.Subset(t, problems(t, res), []string{"verify_video_length", "verify_audio_length", "verify_frame_count"})
	})
}

func TestVerifyFindings(t *testing.T) {
	dir := verifyProject(t)
	cases := []struct {
		name, picture, sound string
		code                 int
		want                 []string
	}{
		{name: "no cut", picture: "color=c=white:s=320x180:r=24:d=2", sound: tone, want: []string{"cuts"}},
		{name: "black and silent", picture: "color=c=black:s=320x180:r=24:d=2", sound: "anullsrc=r=48000:cl=stereo:d=2",
			want: []string{"black", "black", "silence", "silence", "cuts"}},
		{name: "wrong size", picture: "color=c=white:s=640x360:r=24:d=2", sound: tone, code: 3, want: []string{"format", "cuts"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(dir, "other.mp4")
			picture(t, file, tc.picture, tc.sound)
			res := runDalcy(t, dir, "verify", "other.mp4", "--json")
			require.Equal(t, tc.code, res.code, "stderr: %s", res.stderr)
			if tc.code != 0 {
				want := []string{}
				for _, name := range tc.want {
					want = append(want, "verify_"+name)
				}
				require.Equal(t, want, problems(t, res))
				return
			}
			var report checks
			require.NoError(t, json.Unmarshal(res.stdout, &report))
			var warned []string
			for _, c := range report.Checks {
				if c.Status == "warn" {
					warned = append(warned, c.Name)
				}
			}
			require.Equal(t, tc.want, warned)
		})
	}
}

func TestMeasure(t *testing.T) {
	dir := t.TempDir()
	// One second of white then one of black, with a tone that stops after one second.
	picture(t, filepath.Join(dir, "m.mp4"), "color=c=white:s=320x180:r=24:d=2,drawbox=c=black:t=fill:enable='gte(t,1)'",
		"aevalsrc='lt(t,1)*sin(2*PI*440*t)/8':s=48000:d=2")
	var m struct {
		Duration float64 `json:"duration_s"`
		Frames   int     `json:"frames"`
		Size     string  `json:"size"`
		Loudness struct {
			Integrated float64 `json:"integrated_lufs"`
			TruePeak   float64 `json:"true_peak_db"`
		} `json:"loudness"`
		Silence []struct{ From, To float64 } `json:"silence"`
		Black   []struct{ From, To float64 } `json:"black"`
		Cuts    []float64                    `json:"cuts"`
		Luma    []float64                    `json:"luma_per_s"`
	}
	runJSON(t, dir, &m, "measure", "m.mp4")
	require.Equal(t, 48, m.Frames)
	require.InDelta(t, 2, m.Duration, 0.001)
	require.Equal(t, "320x180", m.Size)
	require.Less(t, m.Loudness.Integrated, -10.0)
	require.InDelta(t, -21, m.Loudness.TruePeak, 4)
	require.Len(t, m.Silence, 1)
	require.InDelta(t, 1, m.Silence[0].From, 0.1)
	require.InDelta(t, 2, m.Silence[0].To, 0.1)
	require.Len(t, m.Black, 1)
	require.InDelta(t, 1, m.Black[0].From, 0.05)
	require.Equal(t, []float64{1}, m.Cuts)
	require.Len(t, m.Luma, 2)
	require.Greater(t, m.Luma[0], 200.0)
	require.Less(t, m.Luma[1], 30.0)
}

// A black tail counts its last frame: 12 black frames at 24 fps are 0.5 s, 11 followed by a white one are not.
func TestMeasureBlackTail(t *testing.T) {
	cases := map[string]struct {
		enable string
		want   int
	}{
		"12 frames to the end":  {enable: "gte(n,12)", want: 1},
		"11 frames, then white": {enable: "between(n,12,22)", want: 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			ffmpegRun(t, "-f", "lavfi", "-i", "color=c=white:s=320x180:r=24:d=1,drawbox=c=black:t=fill:enable='"+tc.enable+"'",
				"-c:v", "libx264", "-pix_fmt", "yuv420p", filepath.Join(dir, "m.mp4"))
			var m struct {
				Frames int                          `json:"frames"`
				Black  []struct{ From, To float64 } `json:"black"`
			}
			runJSON(t, dir, &m, "measure", "m.mp4")
			require.Equal(t, 24, m.Frames)
			require.Len(t, m.Black, tc.want)
			if tc.want == 1 {
				require.InDelta(t, 0.5, m.Black[0].From, 0.001)
				require.InDelta(t, 1, m.Black[0].To, 0.001)
			}
		})
	}
}

// The silence check reads the source at the same time as the render does. The picture starts 0.5 s into the file
// and the tone ends before it, so the silent render is right.
func TestVerifySilenceWithDelayedPicture(t *testing.T) {
	dir := t.TempDir()
	ffmpegRun(t, "-itsoffset", "0.5", "-f", "lavfi", "-i", "color=c=white:s=320x180:r=24:d=1",
		"-f", "lavfi", "-i", "aevalsrc='lt(t,0.4)*sin(2*PI*440*t)/8':s=48000:d=1.5",
		"-map", "0:v", "-map", "1:a", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", filepath.Join(dir, "a.mp4"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {a: a.mp4}
tracks:
  - name: main
    kind: video
    clips:
      - {media: a, in: 0s, out: 1s}
`)
	var res struct {
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	runJSON(t, dir, &res, "render")
	require.NotEmpty(t, res.Checks)
	for _, c := range res.Checks {
		require.Equal(t, "pass", c.Status, c.Name)
	}
}

// A render whose output does not match the timeline exits 3 and still leaves its report and sheet. The stand-in
// ffmpeg cuts the output short after a full render.
func TestRenderFailsVerify(t *testing.T) {
	dir := verifyProject(t)
	real, err := exec.LookPath(ffmpegPath())
	require.NoError(t, err)
	wrapper := filepath.Join(dir, "ffmpeg-truncates")
	require.NoError(t, os.WriteFile(wrapper, []byte(`#!/bin/sh
real='`+real+`'
case "$*" in
*-movflags*)
	"$real" "$@" || exit
	for output; do :; done
	"$real" -v error -y -i "$output" -t 1 -c copy cut.mp4 && mv cut.mp4 "$output"
	;;
*) exec "$real" "$@" ;;
esac
`), 0o755))
	t.Setenv("DALCY_FFMPEG", wrapper)

	res := runDalcy(t, dir, "render", "--json")
	require.Equal(t, 3, res.code, "stderr: %s", res.stderr)
	require.Contains(t, problems(t, res), "verify_frame_count")
	require.FileExists(t, filepath.Join(dir, "out.verify.json"))
	require.FileExists(t, filepath.Join(dir, "out.sheet.png"))
}
