package main_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// gradeProject shows one 320×180 color for 24 frames with the given effects.
func gradeProject(t *testing.T, color, effects string) string {
	t.Helper()
	dir := t.TempDir()
	writeProject(t, dir, "edit.dalcy.yaml", header+`tracks:
  - name: main
    kind: video
    clips:
      - color: "`+color+`"
        length: 24f
        effects: `+effects+`
`)
	return dir
}

// invertCube writes a lookup table that turns every color into its opposite.
func invertCube(t *testing.T, file string) {
	t.Helper()
	cube := "LUT_3D_SIZE 2\n"
	for b := range 2 {
		for g := range 2 {
			for r := range 2 {
				cube += strconv.Itoa(1-r) + " " + strconv.Itoa(1-g) + " " + strconv.Itoa(1-b) + "\n"
			}
		}
	}
	require.NoError(t, os.WriteFile(file, []byte(cube), 0o644))
}

func TestColorValues(t *testing.T) {
	cases := map[string]struct {
		color, effects string
		want           [3]int
	}{
		"saturation":    {"#ff0000", "[{color: {saturation: 0}}]", [3]int{76, 76, 76}},
		"contrast":      {"#a0a0a0", "[{color: {contrast: 2}}]", [3]int{195, 195, 195}},
		"gamma":         {"#404040", "[{color: {gamma: 2}}]", [3]int{128, 128, 128}},
		"exposure":      {"#404040", "[{color: {exposure: 1}}]", [3]int{128, 128, 128}},
		"curves":        {"#808080", "[{curves: {master: [[0, 0], [0.5, 0.75], [1, 1]]}}]", [3]int{192, 192, 192}},
		"one channel":   {"#808080", "[{curves: {red: [[0, 0], [1, 0.5]]}}]", [3]int{64, 128, 128}},
		"in list order": {"#404040", "[{color: {exposure: 1}}, {curves: {master: [[0, 1], [1, 0]]}}]", [3]int{127, 127, 127}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := gradeProject(t, tc.color, tc.effects)
			requireColor(t, stillAt(t, dir, "0f"), 160, 90, tc.want[0], tc.want[1], tc.want[2], name)
		})
	}
}

func TestTemperature(t *testing.T) {
	dir := gradeProject(t, "#808080", "[{color: {temperature: 3000}}]")
	r, _, b, _ := stillAt(t, dir, "0f").At(160, 90).RGBA()
	require.Greater(t, int(r>>8), int(b>>8)+30, "a low temperature is warm")
}

// A value that changes over the clip is the same in a full render, a range and a still.
func TestKeyedColor(t *testing.T) {
	for name, tc := range map[string]struct {
		color, effects string
		start, end     int
	}{
		"saturation": {"#ff0000", "[{color: {saturation: [{at: 0f, value: 1}, {at: 20f, value: 0}]}}]", 255, 76},
		"exposure":   {"#404040", "[{color: {exposure: [{at: 0f, value: 0}, {at: 20f, value: 1}]}}]", 64, 128},
	} {
		t.Run(name, func(t *testing.T) {
			dir := gradeProject(t, tc.color, tc.effects)
			var full, part outputResult
			runJSON(t, dir, &full, "render")
			runJSON(t, dir, &part, "render", "--range", "10f-24f")
			require.InDelta(t, tc.start, pixelAt(t, full.Output, 0, 160, 90)[0], 8)
			require.InDelta(t, tc.end, pixelAt(t, full.Output, 22, 160, 90)[0], 8)
			middle := pixelAt(t, full.Output, 10, 160, 90)[0]
			require.NotEqual(t, tc.start, middle)
			require.InDelta(t, middle, pixelAt(t, part.Output, 0, 160, 90)[0], 4)
			r, _, _, _ := stillAt(t, dir, "10f").At(160, 90).RGBA()
			require.InDelta(t, middle, int(r>>8), 8)
		})
	}
}

// A lookup table changes the picture and not the bars around it. Its name may hold characters that filter graphs
// give a meaning.
func TestLUTKeepsBars(t *testing.T) {
	dir := t.TempDir()
	const cube = "look's [1], a:b.cube"
	invertCube(t, filepath.Join(dir, cube))
	ffmpegRun(t, "-f", "lavfi", "-i", "color=c=white:s=180x180:r=24:d=1", "-c:v", "libx264", "-pix_fmt", "yuv420p",
		filepath.Join(dir, "square.mp4"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {square: square.mp4}
tracks:
  - name: main
    kind: video
    clips:
      - {media: square, in: 0f, out: 24f, effects: [{lut: {file: "`+cube+`"}}]}
`)
	var res verified
	runJSON(t, dir, &res, "render")
	require.Less(t, pixelAt(t, res.Output, 0, 160, 90)[0], 10, "the white picture is inverted")
	require.Less(t, pixelAt(t, res.Output, 0, 10, 90)[0], 10, "the bar stays black")
}

// Grading an image on an upper track keeps what it does not cover showing through.
func TestGradeKeepsAlpha(t *testing.T) {
	dir := t.TempDir()
	writeImage(t, filepath.Join(dir, "logo.png"))
	invertCube(t, filepath.Join(dir, "invert.cube"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {logo: logo.png}
tracks:
  - {name: main, kind: video, clips: [{color: "#ff0000", length: 24f}]}
  - name: over
    kind: video
    clips:
      - media: logo
        length: 24f
        effects: [{color: {saturation: 0}}, {lut: {file: invert.cube}}]
`)
	img := stillAt(t, dir, "0f")
	requireColor(t, img, 20, 20, 106, 106, 106, "the green square, grey and inverted")
	requireColor(t, img, 160, 90, 255, 0, 0, "the base shows through")
}

// On the first track an image's clear parts stay black however it is graded.
func TestGradeKeepsClearBlack(t *testing.T) {
	for name, effects := range map[string]string{
		"table":              "[{lut: {file: invert.cube}}]",
		"values then curves": "[{color: {exposure: 1, saturation: 0}}, {curves: {master: [[0, 1], [1, 0]]}}]",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeImage(t, filepath.Join(dir, "logo.png"))
			invertCube(t, filepath.Join(dir, "invert.cube"))
			writeProject(t, dir, "edit.dalcy.yaml", header+`media: {logo: logo.png}
tracks:
  - {name: main, kind: video, clips: [{media: logo, length: 24f, effects: `+effects+`}]}
`)
			requireColor(t, stillAt(t, dir, "0f"), 160, 90, 0, 0, 0, name)
		})
	}
}

// Points a step apart are taken by check and by the render; closer ones by neither.
func TestCurvePointSpacing(t *testing.T) {
	dir := gradeProject(t, "#808080", "[{curves: {master: [[0, 0], [0.003922, 0.01], [1, 1]]}}]")
	var res verified
	runJSON(t, dir, &res, "render")

	dir = gradeProject(t, "#808080", "[{curves: {master: [[0, 0], [0.00392, 0.01], [1, 1]]}}]")
	require.Equal(t, 1, runDalcy(t, dir, "check", "--json").code)
}

func TestGradeDiagnostics(t *testing.T) {
	cases := map[string]struct{ effects, code string }{
		"empty color":        {"[{color: {}}]", "effect"},
		"unknown property":   {"[{color: {hue: 1}}]", "unknown_field"},
		"saturation too big": {"[{color: {saturation: 4}}]", "invalid"},
		"one point":          {"[{curves: {master: [[0, 0]]}}]", "effect"},
		"points falling":     {"[{curves: {master: [[1, 0], [0, 1]]}}]", "effect"},
		"missing table":      {"[{lut: {file: none.cube}}]", "media_file"},
		"no table":           {"[{lut: {}}]", "required"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := gradeProject(t, "#808080", tc.effects)
			res := runDalcy(t, dir, "check", "--json")
			require.Equal(t, 1, res.code, "stdout: %s", res.stdout)
			var out struct {
				Diagnostics []struct {
					Code string `json:"code"`
				} `json:"diagnostics"`
			}
			require.NoError(t, json.Unmarshal(res.stderr, &out), "stderr: %s", res.stderr)
			require.Len(t, out.Diagnostics, 1, "stderr: %s", res.stderr)
			require.Equal(t, tc.code, out.Diagnostics[0].Code, "stderr: %s", res.stderr)
		})
	}
}
