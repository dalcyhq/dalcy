package project

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// FilePath returns the path that leads to the file name written in a project whose folder is dir. FFmpeg runs in that
// folder and opens the name as written, so everything else that opens the file takes its path from here. A dir/.. stays
// in the path, because it leads elsewhere when dir is a link; Windows takes it out itself.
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

// path returns the path that leads to a file named in the project.
func (r *resolver) path(name string) string { return FilePath(r.dir, name) }

// use returns the path of a file that the program is made from, and adds the file to the timeline's Files. Clip media
// is not opened through it: the loader only probes it, and a plan lists the media that it reads.
func (r *resolver) use(name string) string {
	if !slices.Contains(r.files, name) {
		r.files = append(r.files, name)
	}
	return r.path(name)
}
