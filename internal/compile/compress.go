package compile

import (
	"fmt"
	"math"

	"github.com/dalcyhq/dalcy/internal/project"
)

// CompressFilter returns the acompressor of a `compress` effect or track field. The filter takes the threshold and the
// make-up gain as linear levels, and its detector reads a steady tone about 3 dB over its RMS level.
func CompressFilter(c project.Compress) string {
	return fmt.Sprintf("acompressor=threshold=%.9g:ratio=%g:attack=%g:release=%g:makeup=%.9g",
		math.Pow(10, c.Threshold/20), c.Ratio, c.Attack, c.Release, math.Pow(10, c.Makeup/20))
}
