package compile

import (
	"fmt"
	"math"

	"github.com/dalcyhq/dalcy/internal/project"
)

// denoiseMax is the noise reduction in dB of an fft denoise strength of 1, and afftdnDelayDiv gives afftdn's delay in
// samples as twice the sample rate divided by it (25 ms; measured with an impulse at 11.025 to 96 kHz, where
// 2*(rate/80) is exact and rate/40 is a sample too many at some rates).
const (
	denoiseMax     = 40
	afftdnDelayDiv = 80
)

// nlmStrengthDecades is how many powers of ten of anlmdn's strength a denoise strength of 1 spans. anlmdn does
// nothing below a strength of 1 (white noise did not change from 0.0001 to 1 in a measurement), so strength 0.01
// to 1 maps to about 1.1 to 10,000.
const nlmStrengthDecades = 4

// humFilter writes a notch at each of the first h.Harmonics multiples of h.Freq. A two-pole notch keeps the sample
// count and has no delay. It writes nothing when h is nil.
func humFilter(g *graph, h *project.Hum) {
	if h == nil {
		return
	}
	for k := 1; k <= h.Harmonics; k++ {
		fmt.Fprintf(g, "bandreject=f=%d:t=q:w=%g,", k*h.Freq, h.Width)
	}
}

// denoiseFilter writes the clip's denoiser, if it has one. Both filters delay the sound. The sound is padded by as
// many samples so that the filter has put out every sample up to end, and the delay is cut off again, before
// anything counts samples from the start.
func denoiseFilter(g *graph, c *project.PlacedClip, rate int, end int64) {
	if c.Denoise <= 0 {
		return
	}
	filter, delay := fmt.Sprintf("afftdn=nr=%g:nf=%g", c.Denoise*denoiseMax, c.DenoiseFloor), 2*(rate/afftdnDelayDiv)
	if c.DenoiseMethod == project.DenoiseNLM {
		// The delay is the filter's patch plus research time, 2 ms and 6 ms, rounded to a sample (measured at 11.025 to 96 kHz).
		filter, delay = fmt.Sprintf("anlmdn=s=%g", math.Pow(10, nlmStrengthDecades*c.Denoise)), (rate*8+500)/1000
	}
	fmt.Fprintf(g, "apad=whole_len=%d,%s,atrim=start_sample=%d,asetpts=PTS-STARTPTS,", end+int64(delay), filter, delay)
}
