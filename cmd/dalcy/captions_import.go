package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"

	"github.com/dalcyhq/dalcy/internal/captions"
	"github.com/dalcyhq/dalcy/internal/project"
)

// importCaptions reads an .srt or .vtt file, refuses cues that overlap, end after the program or use markup dalcy does
// not draw, and writes the cues as the SRT the project burns in. Nothing is written when a cue is refused.
func (a *app) importCaptions(ctx context.Context, file string) int {
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(file)), ".")
	if format != "srt" && format != "vtt" {
		return a.fail(exitProject, "usage", fmt.Errorf("%s is not an .srt or .vtt file", file))
	}
	a.textOnly = true
	_, tl, _, code := a.load(ctx)
	if tl == nil {
		return code
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return a.fail(exitProject, "usage", err)
	}
	cues, err := captions.Parse(data, format)
	if err == nil {
		// The program ends at its last frame, rounded up to a millisecond.
		err = captions.Check(cues, (tl.Frames()*1000+tl.FPS-1)/tl.FPS)
	}
	if err != nil {
		return a.fail(exitProject, project.CodeInvalid, fmt.Errorf("%s: %w", file, err))
	}
	out := a.output
	if out == "" && tl.Captions != nil {
		out = tl.Captions.File
	}
	if out == "" {
		out = "captions.srt"
	}
	dest := resolve(tl.Dir, out)
	if err := checkSRTDestination(tl, dest, file); err != nil {
		return a.fail(exitProject, "usage", err)
	}
	var srt bytes.Buffer
	if err := captions.WriteSRT(&srt, cues); err != nil {
		return a.fail(exitProject, "write", err)
	}
	if err := writeFileAtomic(dest, srt.Bytes()); err != nil {
		return a.fail(exitProject, "write", err)
	}
	return a.emit(map[string]any{"file": out, "cues": len(cues), "from_s": float64(cues[0].From) / 1000, "to_s": float64(cues[len(cues)-1].To) / 1000})
}

// checkInside refuses a destination that is not a new or existing plain file whose resolved folder is inside dir, so
// that no symlink on the way takes a write outside the project.
func checkInside(dir, dest string) error {
	if st, err := os.Lstat(dest); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a plain file", dest)
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, filepath.Join(parent, filepath.Base(dest)))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%s is outside the project directory", dest)
	}
	return nil
}

// checkSRTDestination refuses a destination that is not a new or existing plain .srt file inside the project's
// directory, or that is the project file, the file being imported (input, empty for none) or a media file the project
// uses. captions import and captions both write SubRip through it.
func checkSRTDestination(tl *project.Timeline, dest, input string) error {
	if !strings.EqualFold(filepath.Ext(dest), ".srt") {
		return fmt.Errorf("%s is not an .srt file; dalcy writes SubRip", dest)
	}
	if err := checkInside(tl.Dir, dest); err != nil {
		return err
	}
	st, err := os.Stat(dest)
	if err != nil {
		return nil // a new file cannot be one of the project's files
	}
	protected := []string{tl.File}
	if input != "" {
		protected = append(protected, input)
	}
	for _, c := range tl.Clips() {
		if c.File != "" {
			protected = append(protected, resolve(tl.Dir, c.File))
		}
	}
	for _, f := range protected {
		if other, err := os.Stat(f); err == nil && os.SameFile(st, other) {
			return fmt.Errorf("%s is the project file, the imported file or a media file, so dalcy will not replace it", dest)
		}
	}
	return nil
}

// writeFileAtomic writes data to a temporary file in file's directory, syncs it and renames it over file, so that a
// failure at any step leaves an earlier file as it was.
func writeFileAtomic(file string, data []byte) error {
	f, err := createTemp(file, ".captions-", "")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}

// createTemp makes the temporary file for file with its final mode, before any text is written to it: the mode of
// file when it exists, so that a private file is never made readable by others, else 0666 less the umask. The name is
// prefix, 16 random hex digits and suffix, beside file; a name that exists is never reused.
func createTemp(file, prefix, suffix string) (*os.File, error) {
	mode := os.FileMode(0o666)
	st, serr := os.Stat(file)
	if serr == nil {
		mode = st.Mode().Perm()
	}
	var f *os.File
	var err error
	for range 10 {
		f, err = os.OpenFile(filepath.Join(filepath.Dir(file), fmt.Sprintf("%s%016x%s", prefix, rand.Uint64(), suffix)),
			os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if !errors.Is(err, os.ErrExist) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	// The umask can only narrow the mode the file was created with; an existing file's mode is applied exactly.
	if serr == nil {
		if err := f.Chmod(mode); err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			return nil, err
		}
	}
	return f, nil
}
