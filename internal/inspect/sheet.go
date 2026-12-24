package inspect

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// MaxTiles is the most stills one sheet holds.
const MaxTiles = 48

const (
	tileWidth   = 480
	labelHeight = 32
)

// Tile is one still of a sheet.
type Tile struct {
	// Seconds is the time of the still, from the start of the timeline or file.
	Seconds float64 `json:"time_s"`
	// Frame is the timeline frame; it is zero for a sheet of a file.
	Frame int `json:"frame"`
	// Clip names the clip under the still, by its id or else its place in the project file.
	Clip string `json:"clip,omitempty"`
}

// Label is the text drawn under the still.
func (t Tile) Label() string {
	label := fmt.Sprintf("%.2fs", t.Seconds)
	if t.Clip != "" {
		label += "  " + t.Clip
	}
	return label
}

// Sheet is a planned grid of stills. Before running Plan, the caller writes Tiles[i].Label() to the file
// LabelFile(i) named when the sheet was planned.
type Sheet struct {
	Plan  *compile.Plan
	Tiles []Tile
}

// SheetFiles names the files of a sheet run, relative to the directory ffmpeg runs in. The names are written into
// the filter graph, so LabelFile must return names without quotes, backslashes or colons.
type SheetFiles struct {
	Graph     string
	Output    string
	LabelFile func(i int) string
}

// TimelineSheet plans a still every second of the timeline, spread further apart when that would exceed MaxTiles.
// tl must not be nil.
func TimelineSheet(tl *project.Timeline, files SheetFiles) (*Sheet, error) {
	tiles, step := timelineTiles(tl)
	plan, err := compile.Picture(tl, compile.Window{}, "all")
	if err != nil {
		return nil, err
	}
	var g strings.Builder
	g.WriteString(plan.Graph)
	fmt.Fprintf(&g, ";\n[all]select='not(mod(n,%d))',", step)
	writeGrid(&g, tiles, files, tl.Width, tl.Height)
	plan.Graph = g.String()
	return &Sheet{Plan: pngPlan(plan, files.Graph, files.Output), Tiles: tiles}, nil
}

// ErrUnknownLength is returned by FileSheet for a file whose picture length is unknown. The container duration is no
// substitute: it also covers sound that runs past the picture, where there is nothing to show.
var ErrUnknownLength = errors.New("the file has no readable picture length; re-encode it (ffmpeg -i IN OUT.mp4)")

// RenderSheet plans the same stills as TimelineSheet, taken from the rendered file at path instead of the sources.
func RenderSheet(tl *project.Timeline, path string, files SheetFiles) *Sheet {
	tiles, step := timelineTiles(tl)
	var g strings.Builder
	fmt.Fprintf(&g, "[0:v:0]select='not(mod(n,%d))',", step)
	writeGrid(&g, tiles, files, tl.Width, tl.Height)
	args := []string{"-hide_banner", "-nostdin", "-y", "-i", compile.FileArg(path)}
	return &Sheet{Plan: pngPlan(&compile.Plan{Graph: g.String(), Args: args}, files.Graph, files.Output), Tiles: tiles}
}

func timelineTiles(tl *project.Timeline) ([]Tile, int) {
	total := tl.Frames()
	step := max(tl.FPS, divUp(total, MaxTiles))
	var tiles []Tile
	for frame := 0; frame < total; frame += step {
		tiles = append(tiles, Tile{Seconds: float64(frame) / float64(tl.FPS), Frame: frame, Clip: clipAt(tl, tl.BaseFrame(frame))})
	}
	return tiles, step
}

// FileSheet plans a still every second of the media file at path, spread further apart when that would exceed
// MaxTiles. Each still is the frame on screen at its time. info describes the file and must not be nil.
func FileSheet(path string, info *ffmpeg.MediaInfo, files SheetFiles) (*Sheet, error) {
	v := info.Video
	if v == nil || v.Width <= 0 || v.Height <= 0 {
		return nil, errors.New("the file has no picture")
	}
	// The stream duration covers a picture with uneven frame spacing, which a frame count over a rate does not.
	seconds := v.Duration
	if seconds <= 0 {
		seconds = v.Seconds()
	}
	if seconds <= 0 {
		return nil, ErrUnknownLength
	}
	step := max(1, int(math.Ceil(seconds/MaxTiles)))
	count := min(MaxTiles, max(1, int(math.Ceil(seconds/float64(step)-1e-6))))
	tiles := make([]Tile, count)
	for i := range tiles {
		tiles[i] = Tile{Seconds: float64(i * step)}
	}
	var g strings.Builder
	// round=up moves each frame to the first grid time at or after its own, so every grid time gets the last frame
	// that started at or before it, repeated across a gap longer than step.
	fmt.Fprintf(&g, "[0:v:0]setpts=PTS-STARTPTS,fps=fps=1/%d:round=up,trim=end_frame=%d,", step, count)
	writeGrid(&g, tiles, files, v.Width, v.Height)
	args := []string{"-hide_banner", "-nostdin", "-y", "-i", compile.FileArg(path)}
	return &Sheet{Plan: pngPlan(&compile.Plan{Graph: g.String(), Args: args}, files.Graph, files.Output), Tiles: tiles}, nil
}

// writeGrid continues a chain of selected frames: scale each to a tile, write its label in a strip under it and
// lay the tiles out in a grid on the [outv] pad. width and height give the picture's shape.
func writeGrid(g *strings.Builder, tiles []Tile, files SheetFiles, width, height int) {
	columns := int(math.Ceil(math.Sqrt(float64(len(tiles)))))
	rows := divUp(len(tiles), columns)
	tileHeight := max(2, int(math.Round(float64(tileWidth)*float64(height)/float64(width)/2))*2)
	fmt.Fprintf(g, "scale=%d:%d:force_original_aspect_ratio=decrease:force_divisible_by=2:reset_sar=1,", tileWidth, tileHeight)
	fmt.Fprintf(g, "pad=%d:%d:-1:-1:black,setsar=1,format=rgb24,", tileWidth, tileHeight)
	fmt.Fprintf(g, "pad=%d:%d:0:0:0x202020", tileWidth, tileHeight+labelHeight)
	for i := range tiles {
		// After select, n counts the stills. expansion=none draws a clip id exactly as written.
		fmt.Fprintf(g, ",drawtext=textfile='%s':expansion=none:fontcolor=white:fontsize=20:x=8:y=%d:enable='eq(n,%d)'",
			files.LabelFile(i), tileHeight+6, i)
	}
	fmt.Fprintf(g, ",tile=%dx%d:padding=4:margin=4[outv]\n", columns, rows)
}

// clipAt names the clips on screen at a frame, from the bottom track up.
func clipAt(tl *project.Timeline, frame int) string {
	var names []string
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if t.Kind == project.KindVideo && frame >= c.Start && frame < c.End() {
				names = append(names, c.Name())
			}
		}
	}
	return strings.Join(names, " + ")
}

func divUp(a, b int) int { return (a + b - 1) / b }
