package compile

import (
	"context"
	"fmt"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// HardwareRefusal returns nil when the project does not use a hardware encoder, a draft uses the browser-compatible
// software encoder, or this machine can encode with it. It otherwise reports why the project's encoder cannot open.
// Only render and check call it, so commands that encode nothing never apply the size rule.
func HardwareRefusal(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, draft bool) error {
	if draft || tl.Output.Hardware == "" {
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

// EditSizeRefusal returns why an edit codec cannot write the full-render picture, or nil. Drafts use H.264 and do not
// inherit the project's edit-codec profile or minimum picture size.
func EditSizeRefusal(tl *project.Timeline, draft bool) error {
	if draft {
		return nil
	}
	vc, _ := project.LookupVideo(tl.Output.VideoCodec)
	if len(vc.Profiles) == 0 {
		return nil
	}
	w, h := project.EncodedSize(tl.Width, tl.Height, false)
	if w >= vc.MinWidth && h >= vc.MinHeight {
		return nil
	}
	return fmt.Errorf("%s writes pictures of at least %dx%d, not the output picture (%dx%d); use a larger output.size",
		vc.Name, vc.MinWidth, vc.MinHeight, w, h)
}
