package compile

import (
	"fmt"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// keyFilters are the filters that clear the key's part of the fitted source picture, which they take in the source's own
// format, at the chroma resolution it has. The picture is converted to full-range 4:4:4 in BT.601 first, with the matrix
// and range the source is coded in named, so that the key color means the color it says (the filters read an RGB color as
// BT.601 full range, and a luma of 0 or 1 is the black or white of the source after its range is expanded). The result is converted back to the source's coding, in yuva420p, the
// format an upper track is padded and encoded in. despill takes only RGB, so the cast is taken out after the key has made the alpha, which it keeps.
func keyFilters(k *project.ClipKey) string {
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
