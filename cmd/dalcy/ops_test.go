package main_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	opsWidth, opsHeight = 64, 48
	opsFrame            = opsWidth * opsHeight * 3 / 2
)

// numberedShot writes 40 seconds at 24 fps in which each frame carries its number in brightness (the low digit on the
// left, the high on the right), has strong color, and in which each second of sound is louder than the last.
func numberedShot(t *testing.T, file string) {
	t.Helper()
	ffmpegRun(t,
		"-f", "lavfi", "-i", "color=c=gray:s=64x48:r=24:d=40,format=yuv420p,"+
			"geq=lum='if(lt(X,32),16+6*mod(N,32),16+6*floor(N/32))':cb=90:cr=200",
		"-f", "lavfi", "-i", "aevalsrc='(floor(t)+1)/64*sin(2*PI*1000*t)':s=48000:d=40,pan=stereo|c0=c0|c1=c0",
		"-c:v", "libx264", "-crf", "0", "-pix_fmt", "yuv420p", "-c:a", "pcm_s16le", file)
}

// decoded is one frame: the source frame it shows and its color inside and outside the test rectangle.
type decoded struct {
	source          int
	grayIn, grayOut bool
}

func decodeFrames(t *testing.T, file string) []decoded {
	t.Helper()
	raw := ffmpegRun(t, "-i", file, "-map", "0:v:0", "-f", "rawvideo", "-pix_fmt", "yuv420p", "-")
	require.Zero(t, len(raw)%opsFrame)
	var out []decoded
	for ; len(raw) > 0; raw = raw[opsFrame:] {
		digit := func(x int) int { return int(math.Round(float64(int(raw[40*opsWidth+x])-16) / 6)) }
		// The chroma planes are half size. (8,8)-(24,24) is the rectangle; (40,40) is outside it.
		gray := func(x, y int) bool {
			at := opsWidth*opsHeight + (y/2)*(opsWidth/2) + x/2
			u, v := int(raw[at]), int(raw[at+opsWidth*opsHeight/4])
			return math.Abs(float64(u-128)) < 4 && math.Abs(float64(v-128)) < 4
		}
		out = append(out, decoded{source: digit(16) + 32*digit(48), grayIn: gray(16, 16), grayOut: gray(40, 40)})
	}
	return out
}

const (
	grayLayer = "  - {op: layer.add, id: grade, from: 28s, to: 34s, effects: [{color: {saturation: 0}}]}\n"
	rectLayer = "  - {op: layer.add, id: grade, from: 28s, to: 34s, effects: [{color: {saturation: 0}}], " +
		"rect: {x: 8, y: 8, w: 16, h: 16}}\n"
	twoSecondCut = "  - {op: range.cut, from: 30s, to: 32s}\n"
)

// opsProject is the 40-second shot as two clips that meet at 30s, followed by the given ops.
func opsProject(t *testing.T, dir, name, ops string) {
	t.Helper()
	writeProject(t, dir, name+".dalcy.yaml", `dalcy: 1
output: {file: `+name+`.mp4, size: 64x48, fps: 24, video: {crf: 0, preset: ultrafast}}
media: {shot: shot.mov}
tracks:
  - name: main
    kind: video
    clips: [{id: a, media: shot, in: 0s, out: 30s}, {id: b, media: shot, in: 30s, out: 40s}]
ops:
`+ops)
}

// The same layer and cut give a different program in each order: a layer processes the frames present when it is
// added, and a later cut removes them with their sound.
func TestOpOrder(t *testing.T) {
	dir := t.TempDir()
	numberedShot(t, filepath.Join(dir, "shot.mov"))
	for name, ops := range map[string]string{
		"layer-cut": grayLayer + twoSecondCut, "cut-layer": twoSecondCut + grayLayer,
		"rect-layer-cut": rectLayer + twoSecondCut, "rect-cut-layer": twoSecondCut + rectLayer,
	} {
		opsProject(t, dir, name, ops)
	}
	// The last graded output frame, and the number of graded frames.
	cases := map[string]struct {
		end, count int
		rect       bool
	}{
		"layer-cut": {end: 768, count: 96}, "cut-layer": {end: 816, count: 144},
		"rect-layer-cut": {end: 768, count: 96, rect: true}, "rect-cut-layer": {end: 816, count: 144, rect: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var res verified
			runJSON(t, dir, &res, "render", "-p", name+".dalcy.yaml")
			requirePass(t, res)
			frames := decodeFrames(t, res.Output)
			require.Len(t, frames, 912)
			graded := 0
			for n, f := range frames {
				want := n
				if n >= 720 {
					want = n + 48
				}
				require.Equal(t, want, f.source, "frame %d shows the wrong source frame", n)
				inside := n >= 672 && n < tc.end
				require.Equal(t, inside, f.grayIn, "frame %d inside the rectangle", n)
				require.Equal(t, inside && !tc.rect, f.grayOut, "frame %d outside the rectangle", n)
				if f.grayIn {
					graded++
				}
			}
			require.Equal(t, tc.count, graded)

			// The sound loses the same two seconds: output second 30 is the source's second 32, at 33/64.
			samples := ffmpegRun(t, "-i", res.Output, "-map", "0:a:0", "-af", "pan=mono|c0=c0", "-f", "f32le", "-")
			require.InDelta(t, 38*48000, len(samples)/4, 48000/24)
			for second, source := range map[int]int{29: 29, 30: 32, 37: 39} {
				high := 0.0
				for i := second*48000 + 4800; i < second*48000+43200; i++ {
					high = max(high, math.Abs(float64(math.Float32frombits(binary.LittleEndian.Uint32(samples[4*i:])))))
				}
				require.InDelta(t, float64(source+1)/64, high, 1.0/200, "sound in output second %d", second)
			}
		})
	}
}

// A range and a still count their frames in the program the ops leave.
func TestOpRangeAndStill(t *testing.T) {
	dir := t.TempDir()
	numberedShot(t, filepath.Join(dir, "shot.mov"))
	opsProject(t, dir, "layer-cut", grayLayer+twoSecondCut)
	var part outputResult
	runJSON(t, dir, &part, "render", "-p", "layer-cut.dalcy.yaml", "--range", "31s-33s")
	frames := decodeFrames(t, part.Output)
	require.Len(t, frames, 48)
	require.Equal(t, 31*24+48, frames[0].source)
	require.True(t, frames[23].grayIn, "the last graded frame, output 767")
	require.False(t, frames[24].grayIn)

	var still outputResult
	runJSON(t, dir, &still, "still", "-p", "layer-cut.dalcy.yaml", "--at", "32s")
	r, g, _, _ := readPNG(t, still.Output).At(40, 40).RGBA()
	require.Greater(t, int(r>>8), int(g>>8)+40, "output 768 is in color when the layer came first")
}

// Cutting inside a dissolve keeps the blend each surviving frame had.
func TestCutInsideDissolve(t *testing.T) {
	dir := t.TempDir()
	base := header + `tracks:
  - name: main
    kind: video
    clips:
      - {color: "#000000", length: 48f}
      - {color: "#ffffff", length: 48f, transition: {kind: dissolve, length: 24f}}
`
	writeProject(t, dir, "edit.dalcy.yaml", base)
	var whole, cut verified
	runJSON(t, dir, &whole, "render")
	writeProject(t, dir, "cut.dalcy.yaml", strings.Replace(base, "out.mp4", "cut.mp4", 1)+
		"ops: [{op: range.cut, from: 30f, to: 36f}]\n")
	runJSON(t, dir, &cut, "render", "-p", "cut.dalcy.yaml")
	require.NotEqual(t, whole.Output, cut.Output)
	requirePass(t, cut)
	for out, source := range map[int]int{29: 29, 30: 36, 35: 41} {
		require.InDelta(t, pixelAt(t, whole.Output, source, 160, 90)[0], pixelAt(t, cut.Output, out, 160, 90)[0], 3,
			"output frame "+strconv.Itoa(out))
	}
}

func TestOpDiagnostics(t *testing.T) {
	const head = header + `tracks:
  - {name: main, kind: video, clips: [{id: a, color: "#000000", length: 48f}]}
ops:
`
	cases := map[string]struct{ ops, code string }{
		"unknown op":       {"  - {op: range.move, from: 0f, to: 1f}", "unsupported"},
		"cut past the end": {"  - {op: range.cut, from: 0f, to: 49f}", "range"},
		"cut everything":   {"  - {op: range.cut, from: 0f, to: 48f}", "range"},
		"cut with an id":   {"  - {op: range.cut, id: x, from: 0f, to: 1f}", "invalid"},
		"layer past a cut": {"  - {op: range.cut, from: 0f, to: 24f}\n  - {op: layer.add, id: g, from: 0f, to: 30f, effects: [{color: {gamma: 2}}]}", "range"},
		"clip's id":        {"  - {op: layer.add, id: a, effects: [{color: {gamma: 2}}]}", "duplicate_id"},
		"no effects":       {"  - {op: layer.add, id: g}", "required"},
		"keyed value":      {"  - {op: layer.add, id: g, effects: [{color: {gamma: [{at: 0f, value: 1}]}}]}", "invalid"},
		"rect outside":     {"  - {op: layer.add, id: g, effects: [{color: {gamma: 2}}], rect: {x: 300, y: 0, w: 40, h: 10}}", "invalid"},
		// The second op is not read: it would be measured against a program that does not exist.
		"only the first": {"  - {op: range.cut, from: 0f, to: 99f}\n  - {op: nothing}", "range"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeProject(t, dir, "edit.dalcy.yaml", head+tc.ops+"\n")
			res := runDalcy(t, dir, "check", "--json")
			require.Equal(t, 1, res.code, "stdout: %s", res.stdout)
			require.Contains(t, string(res.stderr), `"`+tc.code+`"`)
			require.Equal(t, 1, countSeverities(res.stderr), "stderr: %s", res.stderr)
		})
	}
}

func countSeverities(out []byte) int { return bytes.Count(out, []byte(`"severity"`)) }

// A cut may reach into, or lie inside, sound that runs past the picture.
func TestCutSoundPastPicture(t *testing.T) {
	for name, tc := range map[string]struct {
		cut           string
		frames, sound int
	}{
		"inside the tail":    {cut: "from: 30f, to: 36f", frames: 24, sound: 42},
		"across the end":     {cut: "from: 20f, to: 30f", frames: 20, sound: 38},
		"from the beginning": {cut: "from: 0f, to: 6f", frames: 18, sound: 42},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			stereoTone(t, filepath.Join(dir, "tone.wav"))
			writeProject(t, dir, "edit.dalcy.yaml", header+`media: {tone: tone.wav}
tracks:
  - {name: main, kind: video, clips: [{color: "#808080", length: 24f}]}
  - {name: music, kind: audio, clips: [{media: tone, in: 0f, out: 48f}]}
ops: [{op: range.cut, `+tc.cut+`}]
`)
			var res verified
			runJSON(t, dir, &res, "render")
			requirePass(t, res)
			samples := ffmpegRun(t, "-i", res.Output, "-map", "0:a:0", "-af", "pan=mono|c0=c0", "-f", "f32le", "-")
			require.InDelta(t, tc.sound*2000, len(samples)/4, 1100)
			var checked struct {
				Frames int `json:"frames"`
			}
			runJSON(t, dir, &checked, "check")
			require.Equal(t, tc.frames, checked.Frames)
		})
	}
}

// Frames that no op touches decode as they did without the ops, down to their color samples.
func TestOpsLeaveOtherPixels(t *testing.T) {
	dir := t.TempDir()
	// Color that alternates from pixel to pixel pair would be blurred by any filtered conversion.
	ffmpegRun(t, "-f", "lavfi", "-i", "color=c=gray:s=16x16:r=24:d=1,format=yuv420p,"+
		"geq=lum=128:cb='if(mod(X+Y,2),60,200)':cr='if(mod(X+Y,2),200,60)'",
		"-c:v", "libx264", "-crf", "0", "-pix_fmt", "yuv420p", filepath.Join(dir, "checker.mp4"))
	render := func(name, ops string) []byte {
		writeProject(t, dir, name+".dalcy.yaml", `dalcy: 1
output: {file: `+name+`.mp4, size: 16x16, fps: 24, video: {crf: 0, preset: ultrafast}}
media: {c: checker.mp4}
tracks:
  - {name: main, kind: video, clips: [{media: c, in: 0f, out: 24f}]}
`+ops)
		var res outputResult
		runJSON(t, dir, &res, "render", "-p", name+".dalcy.yaml")
		return ffmpegRun(t, "-i", res.Output, "-map", "0:v:0", "-f", "rawvideo", "-pix_fmt", "yuv420p", "-")
	}
	const size = 16 * 16 * 3 / 2
	plain := render("plain", "")
	cut := render("cut", "ops: [{op: range.cut, from: 9f, to: 15f}]\n")
	require.Len(t, cut, 18*size)
	require.Equal(t, plain[:9*size], cut[:9*size], "before the cut")
	require.Equal(t, plain[15*size:], cut[9*size:], "after the cut")

	layered := render("layer", "ops: [{op: layer.add, id: g, from: 12f, to: 24f, "+
		"effects: [{color: {saturation: 0}}], rect: {x: 4, y: 4, w: 8, h: 8}}]\n")
	require.Equal(t, plain[:12*size], layered[:12*size], "before the layer")
	require.NotEqual(t, plain[12*size:], layered[12*size:])
	// The first row of every plane is outside the rectangle.
	require.Equal(t, plain[12*size:12*size+16], layered[12*size:12*size+16])
	require.Equal(t, plain[12*size+256:12*size+256+8], layered[12*size+256:12*size+256+8])
}

// A stretch of black or silence that runs across a cut counts as one.
func TestVerifyAcrossCut(t *testing.T) {
	dir := t.TempDir()
	ffmpegRun(t, "-f", "lavfi", "-i", "color=c=white:s=320x180:r=24:d=1", "-f", "lavfi", "-i",
		"sine=f=440:r=48000:d=1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "pcm_s16le",
		filepath.Join(dir, "white.mov"))
	ffmpegRun(t, "-f", "lavfi", "-i", "color=c=black:s=320x180:r=24:d=1", "-f", "lavfi", "-i",
		"anullsrc=r=48000:cl=stereo", "-t", "1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac",
		filepath.Join(dir, "dark.mp4"))
	writeProject(t, dir, "edit.dalcy.yaml", header+`media: {shot: white.mov}
tracks:
  - {name: main, kind: video, clips: [{id: a, media: shot, in: 0f, out: 24f}]}
ops: [{op: range.cut, from: 9f, to: 15f}]
`)
	// The timeline expects white and a tone; the file it is compared with has neither.
	res := runDalcy(t, dir, "verify", "--json", "dark.mp4")
	// The length checks fail too, because the file is longer than the program; the warnings are what is tested.
	require.Contains(t, string(res.stderr), "black picture from 0.00s to 0.75s")
	require.Contains(t, string(res.stderr), "silent from 0.00s to 0.75s")
}
