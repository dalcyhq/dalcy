package compile

import (
	"fmt"

	"github.com/dalcyhq/dalcy/internal/project"
)

// Splits cuts the picture of tl into n windows of near-equal length that tile it, for rendering apart and joining.
// Each cut is the frame nearest to an even share, so a part may start anywhere in a clip: every effect of a clip is
// a function of its own frames, and a window renders them as the whole render does.
//
// A project with layers or cuts is refused: with cuts every window composes the whole program, and joined parts of a
// project with layers are untested.
func Splits(tl *project.Timeline, n int) ([]Window, error) {
	frames := tl.Frames()
	switch {
	case n < 1:
		return nil, fmt.Errorf("chunks must be at least 1, not %d", n)
	case tl.HasProgramOps():
		return nil, fmt.Errorf("chunks cannot split a project with ops: each part would compose the whole program")
	case n > frames:
		return nil, fmt.Errorf("chunks %d is more than the %d frames of the picture", n, frames)
	}
	out := make([]Window, n)
	for i := range out {
		out[i] = Window{From: frames * i / n, To: frames * (i + 1) / n}
	}
	return out, nil
}
