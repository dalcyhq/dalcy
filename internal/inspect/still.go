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

// Scope plans two PNGs of one timeline frame for judging color: a waveform of its brightness from left to right, and
// a vectorscope of its colors. tl must not be nil.
func Scope(tl *project.Timeline, frame int, graphFile, waveform, vectorscope string) (*compile.Plan, error) {
	args, graph, err := compile.Picture(tl, compile.Window{From: frame, To: frame + 1}, "picture")
	if err != nil {
		return nil, err
	}
	graph += ";\n[picture]format=yuv444p,split[w][v];\n" +
		"[w]waveform=graticule=green:flags=numbers+dots[wave];\n" +
		"[v]vectorscope=mode=color3:graticule=color,scale=512:512:flags=neighbor[vector]"
	args = append(args, "-/filter_complex", graphFile)
	out := compile.FileArg(waveform)
	for _, o := range [][2]string{{"[wave]", out}, {"[vector]", compile.FileArg(vectorscope)}} {
		args = append(args, "-map", o[0], "-frames:v", "1", "-update", "1", o[1])
	}
	return &compile.Plan{Graph: graph, Args: args, Output: out, Frames: 1}, nil
}
