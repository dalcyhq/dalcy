package ffmpeg

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

// MaxScanPackets is the most picture packets a keyframe scan reads. A scan reads from the keyframe before the cut
// point to just after it, so this bounds the gap between keyframes it accepts: 20000 packets is over five minutes at
// 60 frames a second. A scan that reaches it stops and reports ErrScanTooLong; nothing grows with the file's length.
const MaxScanPackets = 20000

// ScanMargin is how many seconds past the cut point a scan reads, and how many seconds before it the seek starts. The
// seek lands on a keyframe by decode time, and a keyframe's picture can show up to a few frames after that, so the
// margin keeps the last keyframe at or before the cut point in the list.
const ScanMargin = 1.0

// ErrScanTooLong is returned by ScanKeys when more than MaxScanPackets packets lie between the keyframe before the
// cut point and the end of the scan.
var ErrScanTooLong = errors.New("too many packets between the keyframes")

// KeyScan is what ScanKeys reads from the first picture stream of a file.
type KeyScan struct {
	// Keys are the timestamps in seconds of the keyframe packets read, in the order the file stores them.
	Keys []float64
	// Codec, Profile, PixFmt, Width, Height, Level and Delay are the stream's parameters as ffprobe reports them. Delay
	// is the number of pictures the decoder holds back (`has_b_frames`): a copy that ends at a time keeps that many
	// more pictures, because packets are cut in decoding order.
	Codec, Profile, PixFmt string
	Width, Height, Level   int
	Delay                  int
	// Tag is the codec tag string, such as `hvc1`.
	Tag string
	// FirstIsKey is set when the first packet read is a keyframe.
	FirstIsKey bool
}

// ScanKeys lists the keyframes of the file's first picture stream from ScanMargin seconds before at, up to ScanMargin
// seconds after it, together with the stream's parameters. It reads at most MaxScanPackets packets.
func (p *Prober) ScanKeys(ctx context.Context, path string, at float64) (*KeyScan, error) {
	from := max(0, at-ScanMargin)
	cmd := exec.CommandContext(ctx, p.tools.FFprobe, "-v", "error", "-select_streams", "v:0",
		"-read_intervals", fmt.Sprintf("%.6f%%%.6f", from, at+ScanMargin),
		"-show_entries", "packet=pts_time,flags:stream=codec_name,profile,pix_fmt,level,width,height,has_b_frames,codec_tag_string",
		"-of", "compact", fileArg(path))
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	proc, err := Start(cmd)
	if err != nil {
		return nil, fmt.Errorf("failed to run ffprobe on %s: %w", path, err)
	}
	scan, scanErr := readKeyScan(out)
	if scanErr != nil {
		// ffprobe may still be writing; ending it is ours to do, since the context is the caller's.
		_ = cmd.Process.Kill()
		_ = proc.Wait()
		return nil, scanErr
	}
	if err := proc.Wait(); err != nil {
		return nil, fmt.Errorf("ffprobe %s: %w", path, err)
	}
	return scan, nil
}

// readKeyScan parses the compact output of ScanKeys' ffprobe call. It stops with ErrScanTooLong at the packet after
// MaxScanPackets.
func readKeyScan(r io.Reader) (*KeyScan, error) {
	scan := &KeyScan{}
	packets := 0
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		kind, rest, _ := strings.Cut(sc.Text(), "|")
		fields := map[string]string{}
		for f := range strings.SplitSeq(rest, "|") {
			k, v, _ := strings.Cut(f, "=")
			fields[k] = v
		}
		switch kind {
		case "packet":
			packets++
			if packets > MaxScanPackets {
				return nil, ErrScanTooLong
			}
			key := strings.HasPrefix(fields["flags"], "K")
			if packets == 1 {
				scan.FirstIsKey = key
			}
			if !key {
				continue
			}
			t, err := strconv.ParseFloat(fields["pts_time"], 64)
			if err != nil {
				continue
			}
			scan.Keys = append(scan.Keys, t)
		case "stream":
			scan.Codec, scan.Profile, scan.PixFmt = fields["codec_name"], fields["profile"], fields["pix_fmt"]
			scan.Tag = fields["codec_tag_string"]
			scan.Width, _ = strconv.Atoi(fields["width"])
			scan.Height, _ = strconv.Atoi(fields["height"])
			scan.Level, _ = strconv.Atoi(fields["level"])
			scan.Delay, _ = strconv.Atoi(fields["has_b_frames"])
		}
	}
	return scan, sc.Err()
}

// HashPackets is how many picture packets a copy's verify check compares with the source's, byte for byte.
const HashPackets = 32

// PacketHashes returns the data hashes (Adler-32) of the first n picture packets of the file's first picture stream
// from at seconds, in the order the file stores them, where the first is the keyframe at or before at. n must be at
// most HashPackets.
func (p *Prober) PacketHashes(ctx context.Context, path string, at float64, n int) ([]string, error) {
	out, err := Output(exec.CommandContext(ctx, p.tools.FFprobe, "-v", "error", "-select_streams", "v:0",
		"-read_intervals", fmt.Sprintf("%.6f%%+#%d", at, min(n, HashPackets)), "-show_data_hash", "adler32",
		"-show_entries", "packet=data_hash", "-of", "compact", fileArg(path)))
	if err != nil {
		return nil, fmt.Errorf("failed to hash the packets of %s: %w", path, err)
	}
	var hashes []string
	for line := range strings.SplitSeq(string(out), "\n") {
		if h, ok := strings.CutPrefix(line, "packet|data_hash="); ok {
			hashes = append(hashes, h)
		}
	}
	return hashes, nil
}
