package compile

import (
	"fmt"

	"github.com/dalcyhq/dalcy/internal/project"
)

// Splits cuts the picture of tl into n windows of near-equal length that tile it, for rendering apart and joining.
// Each cut is the frame nearest to an even share, so a part may start anywhere in a clip: every effect of a clip is
// a function of its own frames, and a window renders them as the whole render does.
//
// A project with transitions is refused: a window that starts inside a chain of transitions and ends in the clip after
// it gives that clip's first frames other chroma than the whole render, so parts would not match it. A project with
// ops is refused too, because the ops count frames from the start of the program and every window would compose all
// of it.
func Splits(tl *project.Timeline, n int) ([]Window, error) {
	frames := tl.Frames()
	switch {
	case n < 1:
		return nil, fmt.Errorf("chunks must be at least 1, not %d", n)
	case len(tl.Steps) > 0:
		return nil, fmt.Errorf("chunks cannot split a project with ops: each part would compose the whole program")
	case n > frames:
		return nil, fmt.Errorf("chunks %d is more than the %d frames of the picture", n, frames)
	}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if c.Overlap > 0 {
				return nil, fmt.Errorf("chunks cannot split a project with transitions (clip %s): its frames would "+
					"not match a single render", c.Name())
			}
		}
	}
	out := make([]Window, n)
	for i := range out {
		out[i] = Window{From: frames * i / n, To: frames * (i + 1) / n}
	}
	return out, nil
}
