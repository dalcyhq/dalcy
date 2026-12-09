package main_test

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// lit counts the pixels inside area whose red part is above half.
func lit(img image.Image, area image.Rectangle) int {
	n := 0
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			if r, _, _, _ := img.At(x, y).RGBA(); r>>8 > 128 {
				n++
			}
		}
	}
	return n
}

func textProject(t *testing.T, tracks string) string {
	t.Helper()
	dir := t.TempDir()
	writeProject(t, dir, "edit.dalcy.yaml", header+"tracks:\n"+tracks)
	return dir
}

var (
	middle = image.Rect(60, 60, 260, 120)
	corner = image.Rect(0, 0, 60, 40)
)

// Text is drawn in the middle, and what it does not cover shows the track below.
func TestTextOverPicture(t *testing.T) {
	dir := textProject(t, `  - {name: main, kind: video, clips: [{color: "#0000ff", length: 24f}]}
  - {name: titles, kind: video, clips: [{text: "HELLO", length: 24f, style: {size: 48}}]}
`)
	img := stillAt(t, dir, "0f")
	require.Greater(t, lit(img, middle), 200, "white letters in the middle")
	require.Zero(t, lit(img, corner))
	requireColor(t, img, 10, 10, 0, 0, 255, "the base shows through")
}

func TestTextOnFirstTrack(t *testing.T) {
	dir := textProject(t, `  - {name: main, kind: video, clips: [{text: "HELLO", length: 24f, style: {size: 48, color: "#ff0000"}}]}
`)
	img := stillAt(t, dir, "0f")
	require.Greater(t, lit(img, middle), 200)
	requireColor(t, img, 10, 10, 0, 0, 0, "black around the text")
	var res verified
	runJSON(t, dir, &res, "render")
	requirePass(t, res)
}

// Characters that filter graphs or drawtext give a meaning are drawn as written, and a second line is drawn below
// the first.
func TestTextIsLiteral(t *testing.T) {
	one := textProject(t, `  - {name: main, kind: video, clips: [{text: "%{n}", length: 24f, style: {size: 32}}]}
`)
	first, later := lit(stillAt(t, one, "0f"), middle), lit(stillAt(t, one, "10f"), middle)
	require.Greater(t, first, 50)
	require.Equal(t, first, later, "%{n} would change from frame to frame")

	odd := textProject(t, `  - name: main
    kind: video
    clips:
      - {text: "it's [a], b;c: d\\e\nsecond line", length: 24f, style: {size: 32}}
`)
	img := stillAt(t, odd, "0f")
	require.Greater(t, lit(img, image.Rect(0, 55, 320, 90)), 100, "first line")
	require.Greater(t, lit(img, image.Rect(0, 92, 320, 130)), 100, "second line")
}

// Spaces at either end of a text move the letters, as they do in the middle.
func TestTextKeepsEdgeSpaces(t *testing.T) {
	left := func(text string) int {
		dir := textProject(t, `  - {name: main, kind: video, clips: [{text: "`+text+`", length: 24f, style: {size: 24}}]}
`)
		img := stillAt(t, dir, "0f")
		for x := range 320 {
			if lit(img, image.Rect(x, 0, x+1, 180)) > 0 {
				return x
			}
		}
		t.Fatalf("no letters drawn for %q", text)
		return 0
	}
	plain := left("ABC")
	require.Greater(t, left("      ABC"), plain+10, "leading spaces")
	require.Less(t, left("ABC      "), plain-10, "trailing spaces")
}

// A grade colors the letters of a title and not the black around them.
func TestGradedTextOnFirstTrack(t *testing.T) {
	dir := textProject(t, `  - name: main
    kind: video
    clips:
      - {text: "HELLO", length: 24f, style: {size: 48}, effects: [{lut: {file: invert.cube}}]}
`)
	invertCube(t, filepath.Join(dir, "invert.cube"))
	img := stillAt(t, dir, "0f")
	requireColor(t, img, 10, 10, 0, 0, 0, "the corner stays black")
	require.Less(t, lit(img, middle), 50, "the white letters are inverted")
}

// The style part of a font name is used, not only its family.
func TestTextBold(t *testing.T) {
	weight := func(font string) int {
		dir := textProject(t, `  - {name: main, kind: video, clips: [{text: "HELLO", length: 24f, style: {font: "`+font+`", size: 48}}]}
`)
		return lit(stillAt(t, dir, "0f"), middle)
	}
	require.Greater(t, weight("DejaVu Sans:bold"), weight("DejaVu Sans")*11/10)
}

func TestTextFontFile(t *testing.T) {
	const system = "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf"
	data, err := os.ReadFile(system)
	if err != nil {
		t.Skipf("no font file at %s", system)
	}
	dir := textProject(t, `  - {name: main, kind: video, clips: [{text: "HELLO", length: 24f, style: {font: "my font.ttf", size: 48}}]}
`)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "my font.ttf"), data, 0o644))
	require.Greater(t, lit(stillAt(t, dir, "0f"), middle), 200)
}

func TestTextDiagnostics(t *testing.T) {
	cases := map[string]struct{ clip, code string }{
		"bad color":        {`{text: a, length: 24f, style: {color: reddish}}`, "invalid"},
		"bad size":         {`{text: a, length: 24f, style: {size: -1}}`, "invalid"},
		"missing font":     {`{text: a, length: 24f, style: {font: none.ttf}}`, "media_file"},
		"style on a color": {`{color: "#000000", length: 24f, style: {size: 10}}`, "invalid"},
		"color beside":     {`{text: a, color: "#000000", length: 24f}`, "invalid"},
		"unknown style":    {`{text: a, length: 24f, style: {weight: bold}}`, "unknown_field"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := textProject(t, "  - {name: main, kind: video, clips: ["+tc.clip+"]}\n")
			res := runDalcy(t, dir, "check", "--json")
			require.Equal(t, 1, res.code, "stdout: %s", res.stdout)
			require.Contains(t, string(res.stderr), `"`+tc.code+`"`)
		})
	}
}

// The scope of a frame shows its brightness and its colors.
func TestScope(t *testing.T) {
	dir := textProject(t, `  - {name: main, kind: video, clips: [{color: "#808080", length: 24f}, {color: "#ff0000", length: 24f}]}
`)
	type scoped struct {
		Waveform    string `json:"waveform"`
		Vectorscope string `json:"vectorscope"`
		Frame       int    `json:"frame"`
	}
	var grey, red scoped
	runJSON(t, dir, &grey, "scope", "--at", "0f")
	runJSON(t, dir, &red, "scope", "--at", "30f")
	require.Equal(t, 30, red.Frame)
	for _, s := range []scoped{grey, red} {
		require.Equal(t, 320, readPNG(t, s.Waveform).Bounds().Dx())
		require.Equal(t, image.Pt(512, 512), readPNG(t, s.Vectorscope).Bounds().Size())
	}
	for _, pair := range [][2]string{{grey.Waveform, red.Waveform}, {grey.Vectorscope, red.Vectorscope}} {
		a, err := os.ReadFile(pair[0])
		require.NoError(t, err)
		b, err := os.ReadFile(pair[1])
		require.NoError(t, err)
		require.NotEqual(t, len(a), 0)
		require.NotEqual(t, a, b)
	}
}
