package compile

import (
	"fmt"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// keyFilters are the filters that clear the key's part of the fitted source picture, which they take in any format and
// leave in yuva420p, the format an upper track is padded and encoded in. The key reads the picture at full
// resolution, where its chroma would otherwise be one sample for each 2×2 pixels, so the edge follows the pixels.
// despill takes only RGB, so the cast is taken out after the key has made the alpha, which it keeps.
func keyFilters(k *project.ClipKey) string {
	var f strings.Builder
	fmt.Fprintf(&f, "format=yuva444p,chromakey=color=0x%s:similarity=%g:blend=%g", strings.TrimPrefix(k.Color, "#")[:6],
		k.Similarity, k.Softness)
	if k.Spill > 0 {
		fmt.Fprintf(&f, ",format=gbrap,despill=type=%s:mix=%g:expand=0,format=yuva444p", k.SpillColor(), k.Spill)
	}
	f.WriteString(",format=yuva420p")
	return f.String()
}
