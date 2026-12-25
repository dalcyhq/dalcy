package compile

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// KeyFilters are the filters that clear the key's part of the fitted source picture, which they take in the source's own
// format, at the chroma resolution it has. The picture is converted to full-range 4:4:4 in BT.601 first, with the matrix
// and range the source is coded in named, so that the key color means the color it says (the filters read an RGB color as
// BT.601 full range, and a luma of 0 or 1 is the black or white of the source after its range is expanded). The result is converted back to the source's coding, in yuva420p, the
// format an upper track is padded and encoded in. despill takes only RGB, so the cast is taken out after the key has made the alpha, which it keeps.
func KeyFilters(k *project.ClipKey) string {
	var f strings.Builder
	fmt.Fprintf(&f, "scale=in_color_matrix=%s:in_range=%s:out_color_matrix=bt601:out_range=pc:flags=accurate_rnd+full_chroma_int,format=yuva444p,",
		k.Matrix, k.Range)
	if k.Luma {
		fmt.Fprintf(&f, "lumakey=threshold=%g:tolerance=%g:softness=%g", k.Level, k.Tolerance, k.Softness)
	} else {
		fmt.Fprintf(&f, "chromakey=color=0x%s:similarity=%g:blend=%g", strings.TrimPrefix(k.Color, "#")[:6], k.Similarity, k.Softness)
	}
	if !k.Luma && k.Spill > 0 {
		fmt.Fprintf(&f, ",scale=in_color_matrix=bt601:in_range=pc:out_range=pc,format=gbrap,despill=type=%s:mix=%g:expand=0,"+
			"scale=out_color_matrix=bt601:out_range=pc,format=yuva444p", k.SpillColor(), k.Spill)
	}
	fmt.Fprintf(&f, ",scale=in_color_matrix=bt601:in_range=pc:out_color_matrix=%s:out_range=%s:flags=accurate_rnd+full_chroma_int,format=yuva420p",
		k.Matrix, k.Range)
	return f.String()
}

// matteAlpha multiplies the alpha of a picture in a yuva format by the matte of mask m, a window placed in output pixels
// as a mask window is: the alpha plane is the only one changed, and the other planes are copied as they are. first is the
// clip frame of the picture's first frame, which the window's keys are counted from. A key's garbage matte and a clip's
// shape mask are both drawn by it. The filter has its own alpha format, yuva420p, so that whatever a stage before it left
// the picture in, the matte has a plane to write.
func (g *graph) matteAlpha(m *project.Mask, first int) string {
	return fmt.Sprintf("format=yuva420p,geq=lum='lum(X,Y)':cb='cb(X,Y)':cr='cr(X,Y)':a='st(9,alpha(X,Y));%s*ld(9)/255'", g.matte(m, first))
}

// GarbageFilter returns the filter the render uses for a key's garbage matte, or a clip's shape mask, on a timeline, for
// the guide to show.
func GarbageFilter(tl *project.Timeline, m *project.Mask, first int) string {
	return (&graph{tl: tl}).matteAlpha(m, first)
}

// matteSource opens the matte file of m as an input of its own and writes the chain that makes its frames for the clip
// frames [first, first+frames): the file is read from its first frame, so a cut or a part of a chunked render shows the
// frames the whole render has. A matte with a speed is played as retimeHead plays a clip of that speed. One that belongs to
// source frames first gets their times, so the program's rate keeps the same source frames of the matte and of the picture.
// The luma is expanded from the range it is coded in to full range, so black is 0 and white 255, and inverted if m is. The
// result is on pad name, in gray, at the file's own size; the caller scales it to a picture.
func (g *graph) matteSource(m *project.Mask, name string, first, frames int) {
	g.inputs = append(g.inputs, input{matte: m.Matte.File})
	// The luma plane is taken as it is coded, so no converter changes its range; a limited-range file is then expanded
	// here, 16 to 0 and 235 to 255, which no scale filter does for a gray stream.
	luma := "extractplanes=y,format=gray"
	if m.Matte.Packed {
		luma = "format=gray"
	}
	if m.Matte.Range == "tv" {
		luma += ",lut=y='clip((val-16)*255/219,0,255)'"
	}
	if m.Invert {
		luma += ",negate"
	}
	grid := frameGrid(g.tl.FPS)
	if src := m.Matte.Source; src != nil {
		// The first tpad gives the last frame an end that fps can see. fps starts at time 0 of the media file, as the
		// picture's does, and the second tpad holds the last frame where the file ends a part of a frame early.
		grid = fmt.Sprintf("tpad=stop_mode=clone:stop=1,settb=%d/%d,setpts='round((N+%d)*%d/%d+%s)',fps=%d:start_time=0,"+
			"tpad=stop_mode=clone:stop=-1,", src.TickNum, src.TickDen, src.First, src.Mul, src.Div,
			strconv.FormatFloat(src.Offset, 'f', -1, 64), g.tl.FPS)
	}
	head := fmt.Sprintf("%strim=start_frame=%d:end_frame=%d,setpts=PTS-STARTPTS,", grid, m.Matte.In+first, m.Matte.In+first+frames)
	if m.Matte.Retime != nil {
		at := m.Matte.ClipFrame() + first
		head = retimeFrames(m.Matte.Retime, grid, m.Matte.In-m.Matte.From, at, at+frames, g.tl.FPS)
	}
	g.chain("[%d:v:0]%ssetsar=1,%s[%s]", len(g.inputs)-1, head, luma, name)
}

// matteCut puts the matte of m, a file, in the alpha of the picture on pad from, which is opaque video, and returns the pad
// that carries it. name labels the pads made here. The matte is scaled to the picture, so it is the clip's fitted picture
// whatever the size of the file.
func (g *graph) matteCut(m *project.Mask, from, name string, first, frames int) string {
	g.matteSource(m, name+"0", first, frames)
	g.chain("[%s]format=yuva420p[%s_p]", from, name)
	g.chain("[%s0][%s_p]scale2ref=flags=bicubic[%s_s][%s_r]", name, name, name, name)
	g.chain("[%s_r][%s_s]alphamerge[%s_a]", name, name, name)
	return name + "_a"
}

// MatteChain returns the chain that makes the frames of the matte file of m for the clip frames [first, first+frames),
// as the render does, for the guide to show.
func MatteChain(tl *project.Timeline, m *project.Mask, first, frames int) string {
	g := &graph{tl: tl}
	g.matteSource(m, "matte", first, frames)
	return g.String()
}

// MatteLevels returns the filter graph, as the render builds the matte of m for the clip frames [first, first+frames),
// that reads the matte at the file's own size and prints the brightest luma of each frame, leaving the frames on pad [out], for verify to
// measure. The file's frames are cut, ranged and inverted by the one function the render uses.
func MatteLevels(tl *project.Timeline, m *project.Mask, first, frames int) string {
	g := &graph{tl: tl}
	g.matteSource(m, "matte", first, frames)
	g.chain("[matte]signalstats,metadata=mode=print:key=lavfi.signalstats.YMAX:file=-[out]")
	return g.String()
}

// MatteInput returns the arguments that open the matte file of m for MatteLevels.
func MatteInput(m *project.Mask) []string { return []string{"-i", FileArg(m.Matte.File)} }
