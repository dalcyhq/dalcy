package project_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
	"github.com/stretchr/testify/require"
)

// fakeProber describes every file as 10 s of 25 fps video with sound; "gone.mp4" does not exist and "endless.mp4"
// has no known picture length.
type fakeProber struct{}

func (fakeProber) Probe(_ context.Context, path string) (*ffmpeg.MediaInfo, error) {
	if filepath.Base(path) == "gone.mp4" {
		return nil, fs.ErrNotExist
	}
	if filepath.Base(path) == "endless.mp4" {
		return &ffmpeg.MediaInfo{Path: path, Duration: 10, Video: &ffmpeg.VideoStream{RateNum: 25, RateDen: 1}}, nil
	}
	return &ffmpeg.MediaInfo{
		Path: path, Duration: 10,
		Video: &ffmpeg.VideoStream{RateNum: 25, RateDen: 1, Frames: 250, Duration: 10},
		Audio: &ffmpeg.AudioStream{SampleRate: 48000, Channels: 2, Duration: 10},
	}, nil
}

const valid = `dalcy: 1
output: {file: out.mp4, size: 640x360, fps: 24}
media: {a: a.mp4, gone: gone.mp4, endless: endless.mp4}
tracks:
  - name: main
    kind: video
    clips:
      - {id: one, media: a, in: 1s, out: 2s}
      - {id: two, media: a, in: 0f, out: 12f}
`

func load(t *testing.T, body string) (*project.Timeline, []project.Diagnostic) {
	t.Helper()
	file := filepath.Join(t.TempDir(), project.DefaultFile)
	require.NoError(t, os.WriteFile(file, []byte(body), 0o644))
	tl, ds, err := project.Load(t.Context(), file, fakeProber{})
	require.NoError(t, err)
	return tl, ds
}

func TestLoadPlacesClips(t *testing.T) {
	tl, ds := load(t, valid)
	require.Empty(t, ds)
	require.NotNil(t, tl)
	clips := tl.Clips()
	require.Len(t, clips, 2)
	require.Equal(t, []int{24, 48, 0}, []int{clips[0].In, clips[0].Out, clips[0].Start})
	require.Equal(t, []int{0, 12, 24}, []int{clips[1].In, clips[1].Out, clips[1].Start})
	require.Equal(t, 36, tl.Frames())
	require.True(t, clips[0].Audio)
}

func TestLoadDiagnostics(t *testing.T) {
	const second = "{id: two, media: a, in: 0f, out: 12f}"
	cases := []struct {
		name     string
		old, new string
		code     string
		severity project.Severity
		line     int
	}{
		{"unknown field", second, "{id: two, media: a, in: 0f, out: 12f, eas: 1}", project.CodeUnknownField, project.SeverityError, 9},
		{"duplicate key", second, "{id: two, media: a, in: 0f, in: 1f, out: 12f}", project.CodeSyntax, project.SeverityError, 9},
		{"bare number", "in: 0f", "in: 0", project.CodeTime, project.SeverityError, 9},
		{"between frames", "in: 1s", "in: 1.01s", project.CodeOffGrid, project.SeverityWarning, 8},
		{"empty range", "out: 12f", "out: 0f", project.CodeRange, project.SeverityError, 9},
		{"past the source", "out: 12f", "out: 241f", project.CodeRange, project.SeverityError, 9},
		{"overlap", second, "{id: two, media: a, in: 0f, out: 12f, at: 10f}", project.CodeOverlap, project.SeverityError, 9},
		{"length on a media clip", "id: two,", "id: two, length: 1s,", project.CodeInvalid, project.SeverityError, 9},
		{"bad volume", "id: two,", "id: two, volume: loud,", project.CodeInvalid, project.SeverityError, 9},
		{"bad color", second, "{color: red, length: 1s}", project.CodeInvalid, project.SeverityError, 9},
		{"color without length", second, "{color: \"#000000\"}", project.CodeRequired, project.SeverityError, 9},
		{"duplicate id", "id: two", "id: one", project.CodeDuplicateID, project.SeverityError, 9},
		{"unknown media", "id: two, media: a", "id: two, media: b", project.CodeUnknownMedia, project.SeverityError, 9},
		{"missing file", "id: two, media: a", "id: two, media: gone", project.CodeMediaFile, project.SeverityError, 3},
		{"unknown picture length", "id: two, media: a", "id: two, media: endless", project.CodeUnknownLength, project.SeverityError, 3},
		{"output over media", "file: out.mp4", "file: ./a.mp4", project.CodeOutputConflict, project.SeverityError, 2},
		{"odd size", "640x360", "641x360", project.CodeInvalid, project.SeverityError, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tl, ds := load(t, strings.Replace(valid, tc.old, tc.new, 1))
			require.Len(t, ds, 1)
			require.Equal(t, tc.code, ds[0].Code, ds[0].Message)
			require.Equal(t, tc.severity, ds[0].Severity)
			require.Equal(t, tc.line, ds[0].Line, ds[0].String())
			require.Equal(t, tc.severity == project.SeverityWarning, tl != nil)
		})
	}
}

func TestLoadWarnsOnManyClips(t *testing.T) {
	for _, count := range []int{project.WarnClips, project.WarnClips + 1} {
		body := valid + strings.Repeat("      - {media: a, in: 0f, out: 1f}\n", count-2)
		tl, ds := load(t, body)
		require.NotNil(t, tl)
		if count <= project.WarnClips {
			require.Empty(t, ds)
			continue
		}
		require.Len(t, ds, 1)
		require.Equal(t, project.CodeClipCount, ds[0].Code)
		require.Equal(t, project.SeverityWarning, ds[0].Severity)
	}
}

func TestParseTime(t *testing.T) {
	for _, tc := range []struct {
		text    string
		frame   int64
		onGrid  bool
		invalid bool
	}{
		{text: "3.125s", frame: 75, onGrid: true},
		{text: "60f", frame: 60, onGrid: true},
		{text: "0.1s", frame: 2},
		{text: "0.0625s", frame: 2}, // halfway rounds up
		{text: "2", invalid: true},
		{text: "-1s", invalid: true},
		{text: "1.5f", invalid: true},
		{text: "1e3s", invalid: true},
	} {
		t.Run(tc.text, func(t *testing.T) {
			parsed, err := project.ParseTime(tc.text)
			if tc.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			frame, onGrid := parsed.Frame(24)
			require.Equal(t, tc.frame, frame)
			require.Equal(t, tc.onGrid, onGrid)
		})
	}
}

// An upper video track costs as much memory as several clips.
func TestUpperTracksCountTowardWarning(t *testing.T) {
	clips := strings.Repeat("      - {color: \"#000000\", length: 1f}\n", project.WarnClips-9)
	head := "dalcy: 1\noutput: {file: out.mp4, size: 64x36, fps: 24}\ntracks:\n  - name: main\n    kind: video\n    clips:\n" + clips
	upper := "  - {name: u, kind: video, clips: [{color: \"#000000\", length: 1f}]}\n"
	for tracks, warns := range map[int]int{1: 0, 2: 1} {
		file := filepath.Join(t.TempDir(), "edit.dalcy.yaml")
		require.NoError(t, os.WriteFile(file, []byte(head+strings.Repeat(upper, tracks)), 0o644))
		_, ds, err := project.Load(t.Context(), file, fakeProber{})
		require.NoError(t, err)
		require.Len(t, ds, warns, "%d upper tracks", tracks)
	}
}
