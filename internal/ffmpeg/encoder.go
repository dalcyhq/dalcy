package ffmpeg

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// EncoderProbeTimeout bounds one encoder probe.
const EncoderProbeTimeout = 30 * time.Second

// instanceRe matches the `[name @ 0x...]` prefix ffmpeg puts before a message.
var instanceRe = regexp.MustCompile(`\[[^\]]*@ 0x[0-9a-f]+\] `)

var probed sync.Map // probeKey -> error, so one process opens each encoder once

type probeKey struct {
	ffmpeg, encoder string
	w, h            int
}

// OpenEncoder encodes one picture of the given size with encoder and reports why it failed, or nil. A name in
// `ffmpeg -encoders` does not show that the encoder opens: hardware encoders are listed on machines without the
// hardware, so only a real encode answers. The result is kept for the life of the process.
func (t *Tools) OpenEncoder(ctx context.Context, encoder string, w, h int) error {
	key := probeKey{t.FFmpeg, encoder, w, h}
	if v, ok := probed.Load(key); ok {
		err, _ := v.(error)
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, EncoderProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.FFmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i",
		fmt.Sprintf("color=s=%dx%d:r=30", w, h), "-frames:v", "1", "-c:v", encoder, "-pix_fmt", "yuv420p", "-f", "null", "-")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	var result error
	if err := cmd.Run(); err != nil {
		result = errors.New(firstMessage(stderr.String(), err))
	}
	// A cancelled run says nothing about the encoder.
	if ctx.Err() == nil {
		probed.Store(key, result)
	}
	return result
}

// firstMessage returns the first message line ffmpeg printed, without the instance prefix.
func firstMessage(stderr string, err error) string {
	for _, line := range strings.Split(stderr, "\n") {
		if line = strings.TrimSpace(instanceRe.ReplaceAllString(line, "")); line != "" {
			return line
		}
	}
	return err.Error()
}
