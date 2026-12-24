package project

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// FilePath returns the path of the file that FFmpeg, which runs in dir, opens for a name in its arguments or graph. A
// dir/.. stays in the path, because it leads elsewhere when dir is a link; Windows takes it out itself. The loader finds
// files with filepath.Join, which takes it out too, so it gives FFmpeg names that lead to the files it found (see
// ffmpegName).
func FilePath(dir, name string) string {
	switch {
	case filepath.IsAbs(name):
		return name
	case runtime.GOOS == "windows" || !hasParent(dir) && !hasParent(name):
		return filepath.Join(dir, name)
	case dir == "" || dir == ".":
		return name
	}
	return strings.TrimSuffix(dir, "/") + "/" + name
}

func hasParent(path string) bool { return slices.Contains(strings.Split(path, "/"), "..") }

// ffmpegName returns what FFmpeg, which runs in dir, is given so that it opens filepath.Join(dir, name), the file the
// loader reads for a relative name. An absolute name, which the loader opens as written, and a name without a .. are
// returned as they are. Otherwise the name is cleaned, and where it still leads up from a dir that is a link, it is made
// absolute.
func ffmpegName(dir, name string) string {
	if runtime.GOOS == "windows" || filepath.IsAbs(name) || !hasParent(name) {
		return name
	}
	clean := filepath.Clean(name)
	parts := strings.Split(clean, "/")
	n := 0
	for n < len(parts) && parts[n] == ".." {
		n++
	}
	if n == 0 {
		return clean
	}
	up := strings.Join(parts[:n], "/")
	want := filepath.Join(dir, up)
	if sameFile(FilePath(dir, up), want) {
		return clean
	}
	return filepath.Join(physicalAbs(want), filepath.Join(parts[n:]...))
}

func sameFile(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}

// physicalAbs makes a clean path absolute as the system reads it. filepath.Abs starts from $PWD, which may hold a link
// that a leading .. would then be taken against. The path is returned as it is when the working directory cannot be read.
func physicalAbs(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	cwd, err := os.Getwd()
	if err != nil {
		return path
	}
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return path
	}
	return filepath.Join(real, path)
}

// input returns the name FFmpeg is given for a media file or lookup table: the cleaned name, unless the name holds a ..
// that cleaning could take elsewhere.
func (r *resolver) input(name string) string {
	if !hasParent(name) {
		return filepath.Clean(name)
	}
	return ffmpegName(r.dir, name)
}

// cleanedInput is input for a file the loader checks by its cleaned path even when the name is absolute: a matte and the
// output.
func (r *resolver) cleanedInput(name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return r.input(name)
}

// FontFile reports whether FFmpeg reads a text clip's font from a file. It tries any name as a file before it asks
// fontconfig.
func (tl *Timeline) FontFile(font string) bool {
	st, err := os.Stat(FilePath(tl.Dir, font))
	return err == nil && st.Mode().IsRegular()
}

// opened records that the loader opened path for the file name of the project, and returns path.
func (r *resolver) opened(name, path string) string {
	if r.files == nil {
		r.files = map[string]string{}
	}
	r.files[name] = path
	return path
}
