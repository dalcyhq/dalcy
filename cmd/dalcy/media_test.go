package main_test

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// The test pictures carry a barcode: barcodeBits blocks across the frame, white for a set bit, low bit first. The
// top 4 bits are the clip id and the low 12 bits the source frame number.
const (
	barcodeBits = 16
	blockWidth  = 20
	picWidth    = barcodeBits * blockWidth
	picHeight   = 180
	audioRate   = 48000
)

// source describes one generated media file.
type source struct {
	name    string
	id      int
	fps     int
	seconds float64
	tone    int // Hz; 0 means no audio stream
}

func ffmpegPath() string {
	if p := os.Getenv("DALCY_FFMPEG"); p != "" {
		return p
	}
	return "ffmpeg"
}

func ffmpegRun(t *testing.T, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), ffmpegPath(), append([]string{"-hide_banner", "-v", "error", "-nostdin", "-y"}, args...)...)
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	require.NoError(t, err, "ffmpeg failed: %s", stderr.data)
	return out
}

// limitedBuffer keeps the first few kilobytes written to it, to bound failure output.
type limitedBuffer struct{ data []byte }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := 4096 - len(b.data); room > 0 {
		b.data = append(b.data, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func barcodeFilter(s source) string {
	return fmt.Sprintf("color=c=black:s=%dx%d:r=%d:d=%g,format=yuv420p,"+
		"geq=lum='if(bitand(%d+N,pow(2,floor(X/%d))),235,16)':cb=128:cr=128",
		picWidth, picHeight, s.fps, s.seconds, s.id*4096, blockWidth)
}

func generate(t *testing.T, dir string, s source) {
	t.Helper()
	args := []string{"-f", "lavfi", "-i", barcodeFilter(s)}
	if s.tone > 0 {
		args = append(args, "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:sample_rate=%d:duration=%g", s.tone, audioRate, s.seconds),
			"-c:a", "aac", "-b:a", "128k")
	}
	args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-crf", "12", "-pix_fmt", "yuv420p", filepath.Join(dir, s.name))
	ffmpegRun(t, args...)
}

// barcodes returns the barcode value of every frame of the file.
func barcodes(t *testing.T, file string) []int {
	t.Helper()
	raw := ffmpegRun(t, "-i", file, "-map", "0:v:0", "-fps_mode", "passthrough", "-pix_fmt", "gray", "-f", "rawvideo", "-")
	size := picWidth * picHeight
	require.Zero(t, len(raw)%size, "decoded picture is not a whole number of %dx%d frames", picWidth, picHeight)
	var out []int
	for frame := 0; frame < len(raw)/size; frame++ {
		row := raw[frame*size+picWidth*(picHeight/2):]
		value := 0
		for bit := range barcodeBits {
			if row[bit*blockWidth+blockWidth/2] > 127 {
				value |= 1 << bit
			}
		}
		out = append(out, value)
	}
	return out
}

// samples decodes the left channel of the file's sound.
func samples(t *testing.T, file string) []float64 {
	t.Helper()
	raw := ffmpegRun(t, "-i", file, "-map", "0:a:0", "-af", "pan=mono|c0=c0", "-f", "f32le", "-")
	out := make([]float64, len(raw)/4)
	for i := range out {
		out[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:])))
	}
	return out
}

// amplitude measures the strength of one frequency in a block of samples (Goertzel).
func amplitude(block []float64, hz int) float64 {
	coeff := 2 * math.Cos(2*math.Pi*float64(hz)/audioRate)
	var s1, s2 float64
	for _, x := range block {
		s1, s2 = x+coeff*s1-s2, s1
	}
	power := s1*s1 + s2*s2 - coeff*s1*s2
	return 2 * math.Sqrt(math.Max(power, 0)) / float64(len(block))
}

// frameSound returns the middle half of the samples under output frame n, away from the AAC smear at cuts.
func frameSound(t *testing.T, sound []float64, n, fps int) []float64 {
	t.Helper()
	per := audioRate / fps
	from, to := n*per+per/4, n*per+3*per/4
	require.LessOrEqual(t, to, len(sound), "sound ends before output frame %s", strconv.Itoa(n))
	return sound[from:to]
}

// sineAmplitude is the amplitude of ffmpeg's sine source.
const sineAmplitude = 1.0 / 8

// monoUpmix is the level of each side after a mono source becomes stereo.
var monoUpmix = math.Sqrt2 / 2

func requireTone(t *testing.T, sound []float64, n, fps, hz int, others []int) {
	t.Helper()
	block := frameSound(t, sound, n, fps)
	want := sineAmplitude * monoUpmix
	got := amplitude(block, hz)
	require.InDelta(t, want, got, want*0.2, "output frame %d: level of the %d Hz tone", n, hz)
	for _, other := range others {
		if other != hz {
			require.Less(t, amplitude(block, other), want*0.2, "output frame %d: the %d Hz tone of another clip is audible", n, other)
		}
	}
}

func requireSilence(t *testing.T, sound []float64, n, fps int) {
	t.Helper()
	for _, x := range frameSound(t, sound, n, fps) {
		require.Less(t, math.Abs(x), 0.005, "output frame %d should be silent", n)
	}
}
