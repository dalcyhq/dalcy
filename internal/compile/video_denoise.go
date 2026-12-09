package compile

import (
	"fmt"
	"math"

	"github.com/dalcyhq/dalcy/internal/project"
)

// DenoiseFilters maps each `video_denoise` method to the filter that strength s (0.1 to 1) stands for. It is one table,
// so the filter text, the check and the guide cannot disagree. At 0.5, hqdn3d has its own defaults 4:3:6:4.5.
// nlmeans has chroma planes off by default, so pc and rc are set.
var DenoiseFilters = map[string]func(s float64) string{
	"hqdn3d":  func(s float64) string { return fmt.Sprintf("hqdn3d=%.4g:%.4g:%.4g:%.4g", 8*s, 6*s, 12*s, 9*s) },
	"nlmeans": func(s float64) string { return fmt.Sprintf("nlmeans=s=%.4g:p=7:pc=7:r=15:rc=15", math.Max(1, 10*s)) },
}

// DenoiseChain is the filter text of a `video_denoise` method at a strength.
func DenoiseChain(method string, strength float64) string {
	return DenoiseFilters[method](strength)
}

// Stateless is the methods that treat each frame alone. hqdn3d carries state from frame to frame, so it must start at
// the clip's first frame; nlmeans does not, so a piece can be cut before it and a slow filter sees only those frames.
const stateless = "nlmeans"

// DenoisedFrames gives the filters for `frames` frames of clip c from clip frame `first` on, fitted to the output size
// and before any bars: the render and the `noise` check both build their picture from it, so they cannot differ.
// skip is the frames before the start of the input, which a seek leaves out. With denoise false it gives the same
// frames unfiltered. With more set, the caller cuts the piece after more filters, so the filter runs over the whole
// range and no cut is made here.
func DenoisedFrames(tl *project.Timeline, c *project.PlacedClip, skip, first, frames int, denoise, more bool) string {
	chain := stabSource(tl, c, skip)
	d := c.VideoDenoise
	switch {
	case !denoise || d == nil:
		return chain + "," + pieceFrames(first, frames)
	case more:
		return chain + "," + DenoiseChain(d.Method, d.Strength)
	case d.Method == stateless:
		return chain + "," + pieceFrames(first, frames) + "," + DenoiseChain(d.Method, d.Strength)
	}
	return chain + "," + DenoiseChain(d.Method, d.Strength) + "," + pieceFrames(first, frames)
}

// pieceFrames cuts the frames of a piece, `first` frames in and `frames` long, out of a clip's whole range.
func pieceFrames(first, frames int) string {
	return fmt.Sprintf("trim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS", first, first+frames)
}
