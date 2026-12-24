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
// most files with filepath.Join, which takes it out too, so the two can open different files.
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
