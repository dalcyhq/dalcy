package ffmpeg

// FileStamp tells a file that a render reads from the one that was at its path before. ChangeTime and Inode are zero on
// systems other than Linux and macOS. The times are Unix nanoseconds.
type FileStamp struct {
	Size, ModTime, ChangeTime int64
	Inode                     uint64
}

// Identified reports whether s has an inode. A stamp without one may stay the same when the file is replaced.
func (s FileStamp) Identified() bool { return s.Inode != 0 }
