package compile

import (
	"context"
	"fmt"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// HardwareRefusal returns nil when the project does not use a hardware encoder or this machine encodes with it,
// and otherwise an error that names the reason. It encodes one picture at the project's size, because a listed
// encoder can still fail to open. It encodes at the size the render encodes (project.EncodedSize, which a draft
// scales down). Render and check both call it; nothing falls back to software.
func HardwareRefusal(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, draft bool) error {
	if tl.Output.Hardware == "" {
		return nil
	}
	vc, _ := project.LookupVideo(tl.Output.VideoCodec)
	w, h := project.EncodedSize(tl.Width, tl.Height, draft)
	if err := tools.OpenEncoder(ctx, vc.NVENC.Encoder, w, h); err != nil {
		return fmt.Errorf("output.video.hardware: %s does not open on this machine at %dx%d: %w; "+
			"remove hardware to encode in software", vc.NVENC.Encoder, w, h, err)
	}
	return nil
}
