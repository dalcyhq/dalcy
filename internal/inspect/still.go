// Package inspect builds the FFmpeg runs that let a person or an agent look at a timeline or a media file.
package inspect

import (
	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/project"
)

// Still plans a PNG of one timeline frame at the output size. tl must not be nil.
func Still(tl *project.Timeline, frame int, graphFile, output string) (*compile.Plan, error) {
	args, graph, err := compile.Picture(tl, compile.Window{From: frame, To: frame + 1}, "outv")
	if err != nil {
		return nil, err
	}
	return pngPlan(args, graph, graphFile, output), nil
}

// pngPlan finishes a run that writes the single frame of the [outv] pad as a PNG.
func pngPlan(args []string, graph, graphFile, output string) *compile.Plan {
	out := compile.FileArg(output)
	args = append(args, "-/filter_complex", graphFile, "-map", "[outv]", "-frames:v", "1", "-update", "1", out)
	return &compile.Plan{Graph: graph, Args: args, Output: out, Frames: 1}
}
