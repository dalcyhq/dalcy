package compile

import (
	"context"
	"fmt"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// HardwareRefusal returns nil when the project does not use a hardware encoder or this machine encodes with it,
// and otherwise an error that names the reason: a size the table refuses, or an encoder that does not open. It checks
// the size the render encodes (project.EncodedSize, which a draft scales down) and opens the encoder with one real
// picture of that size, because a listed encoder can still fail to open. Only render and check call it, so a command
// that encodes nothing never applies the size rule. Nothing falls back to software.
func HardwareRefusal(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, draft bool) error {
	if tl.Output.Hardware == "" {
		return nil
	}
	vc, _ := project.LookupVideo(tl.Output.VideoCodec)
	w, h := project.EncodedSize(tl.Width, tl.Height, draft)
	picture := "the output picture"
	if draft {
		picture = "the --draft picture"
	}
	if why := vc.NVENC.Refusal(w, h); why != "" {
		return fmt.Errorf("output.video.hardware: %s for %s (%dx%d); remove hardware to encode in software", why, picture, w, h)
	}
	if err := tools.OpenEncoder(ctx, vc.NVENC.Encoder, w, h); err != nil {
		return fmt.Errorf("output.video.hardware: %s does not open on this machine for %s (%dx%d): %w; "+
			"remove hardware to encode in software", vc.NVENC.Encoder, picture, w, h, err)
	}
	return nil
}

// EditSizeRefusal returns why an edit codec cannot write the picture a render encodes (project.EncodedSize, which a
// draft scales down), or nil. The loader refuses an output size below the codec's smallest picture; this catches the
// draft picture, and render, check and Build all call it.
func EditSizeRefusal(tl *project.Timeline, draft bool) error {
	vc, _ := project.LookupVideo(tl.Output.VideoCodec)
	if len(vc.Profiles) == 0 {
		return nil
	}
	w, h := project.EncodedSize(tl.Width, tl.Height, draft)
	if w >= vc.MinWidth && h >= vc.MinHeight {
		return nil
	}
	picture := "the output picture"
	if draft {
		picture = "the --draft picture"
	}
	return fmt.Errorf("%s writes pictures of at least %dx%d, not %s (%dx%d); render without --draft or use a larger output.size",
		vc.Name, vc.MinWidth, vc.MinHeight, picture, w, h)
}
