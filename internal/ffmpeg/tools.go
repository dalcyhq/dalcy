// Package ffmpeg finds and version-checks the ffmpeg and ffprobe programs, runs them, reads render progress and
// probes media files.
package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
)

// MinMajor and MinMinor give the oldest FFmpeg release dalcy accepts.
const (
	MinMajor = 9
	MinMinor = 1
)

// EnvFFmpeg names the environment variable that points at the ffmpeg program. ffprobe is looked up in the same
// directory first, then on PATH.
const EnvFFmpeg = "DALCY_FFMPEG"

// Tools holds the paths of a version-checked ffmpeg and ffprobe pair.
type Tools struct {
	FFmpeg  string
	FFprobe string
	// Version is the version string ffmpeg prints, such as "n9.1-15-gf808c539ae-20261208".
	Version string
}

// ErrNotFound is returned by Find when ffmpeg or ffprobe cannot be located.
var ErrNotFound = errors.New("ffmpeg not found")

// Find locates ffmpeg (from DALCY_FFMPEG, else PATH) and ffprobe (beside ffmpeg, else PATH), and refuses an
// ffmpeg older than MinMajor.MinMinor.
func Find(ctx context.Context) (*Tools, error) {
	if _, err := stallTimeout(); err != nil {
		return nil, err
	}
	ffmpegPath, err := lookFFmpeg()
	if err != nil {
		return nil, err
	}
	ffprobePath, err := lookFFprobe(ffmpegPath)
	if err != nil {
		return nil, err
	}

	out, err := Output(exec.CommandContext(ctx, ffmpegPath, "-hide_banner", "-version"))
	if err != nil {
		return nil, fmt.Errorf("failed to run %s -version: %w", ffmpegPath, err)
	}
	version, major, minor, err := ParseVersion(out)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ffmpegPath, err)
	}
	if major < MinMajor || (major == MinMajor && minor < MinMinor) {
		return nil, fmt.Errorf("%s is version %s; dalcy needs FFmpeg %d.%d or newer", ffmpegPath, version, MinMajor, MinMinor)
	}
	return &Tools{FFmpeg: ffmpegPath, FFprobe: ffprobePath, Version: version}, nil
}

func lookFFmpeg() (string, error) {
	if p := os.Getenv(EnvFFmpeg); p != "" {
		abs, err := exec.LookPath(p)
		if err != nil {
			return "", fmt.Errorf("%w: %s=%s: %w", ErrNotFound, EnvFFmpeg, p, err)
		}
		return filepath.Abs(abs)
	}
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", fmt.Errorf("%w on PATH (set %s to its path): %w", ErrNotFound, EnvFFmpeg, err)
	}
	return filepath.Abs(p)
}

func lookFFprobe(ffmpegPath string) (string, error) {
	sibling := filepath.Join(filepath.Dir(ffmpegPath), "ffprobe")
	if p, err := exec.LookPath(sibling); err == nil {
		return p, nil
	}
	p, err := exec.LookPath("ffprobe")
	if err != nil {
		return "", fmt.Errorf("%w: no ffprobe beside %s or on PATH: %w", ErrNotFound, ffmpegPath, err)
	}
	return filepath.Abs(p)
}

var versionRe = regexp.MustCompile(`^ffmpeg version (\S+)`)
var releaseRe = regexp.MustCompile(`^n?(\d+)\.(\d+)`)

// ParseVersion reads the first line of `ffmpeg -version` and returns the version string with its major and minor
// release numbers. A development build without a release number (such as "N-12345-gabcdef") is an error, because
// its feature set cannot be told from the string.
func ParseVersion(out []byte) (string, int, int, error) {
	line, _, _ := bytes.Cut(out, []byte("\n"))
	m := versionRe.FindSubmatch(line)
	if m == nil {
		return "", 0, 0, fmt.Errorf("cannot read the version from %q", line)
	}
	version := string(m[1])
	r := releaseRe.FindStringSubmatch(version)
	if r == nil {
		return version, 0, 0, fmt.Errorf("version %q has no release number; use an FFmpeg %d.%d release build", version, MinMajor, MinMinor)
	}
	major, _ := strconv.Atoi(r[1])
	minor, _ := strconv.Atoi(r[2])
	return version, major, minor, nil
}
