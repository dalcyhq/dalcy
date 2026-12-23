package inspect

import (
	"context"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// narrowing is how many dB the level spread of a compressed clip must lose, at least.
const narrowing = 1.0

var rmsLevelRe = regexp.MustCompile(`lavfi\.astats\.Overall\.RMS_level=(\S+)`)

// quietDB is the level under which a block of the source is not audible, and is left out of the spread. A source with
// no block above it is reported as not measured.
const quietDB = -50.0

// silentDB is the level blockLevels gives digital silence. A render block this quiet where the source is not cannot be
// compared, so the span is left out.
const silentDB = -120.0

// compressSkips says which clips and spans the compress check leaves out. The catalog and the report both print it.
const compressSkips = "a clip that is retimed, ducked, under other sound, on a program with cuts or has keyed volume, " +
	"a clip's fades, and a span too short or too quiet in the render to measure are left out"

// compressSpan is the shortest span of a clip, in seconds, that the compress check measures.
const compressSpan = 1.0

// blockLevels returns the 100 ms RMS levels, in dB, of one range of a file's sound. Silence reads as -120 dB.
func blockLevels(ctx context.Context, tools *ffmpeg.Tools, dir, file string, from, length float64) ([]float64, error) {
	filter := fmt.Sprintf("atrim=start=%.6f:duration=%.6f,aresample=48000,asetnsamples=n=4800:p=0,"+
		"astats=metadata=1:reset=1:measure_perchannel=none:measure_overall=RMS_level,ametadata=mode=print:key=lavfi.astats.Overall.RMS_level",
		from, length)
	cmd := exec.CommandContext(ctx, tools.FFmpeg, "-hide_banner", "-nostdin", "-nostats", "-i", file, "-map", "0:a:0",
		"-af", filter, "-f", "null", "-")
	cmd.Dir = dir
	out, err := ffmpeg.CombinedOutput(cmd)
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return nil, fmt.Errorf("failed to measure the level of %s: %w: %s", file, err, lines[len(lines)-1])
	}
	var levels []float64
	for _, m := range rmsLevelRe.FindAllSubmatch(out, -1) {
		v, err := strconv.ParseFloat(string(m[1]), 64)
		if err != nil || math.IsNaN(v) {
			continue
		}
		levels = append(levels, max(v, silentDB))
	}
	return levels, nil
}

// levelSpreads returns the 95th minus the 10th percentile of the block levels of the source and of the render, taken
// over the same blocks: the ones where the source is louder than quietDB. Choosing the blocks by the source alone
// keeps a constant gain, which moves every level of the render alike, from changing which blocks count. It also
// returns how many blocks were counted, or -1 when the render is silent where the source is audible.
func levelSpreads(src, got []float64) (float64, float64, int) {
	var a, b []float64
	for i := range min(len(src), len(got)) {
		if src[i] > quietDB {
			if got[i] <= silentDB {
				return 0, 0, -1
			}
			a, b = append(a, src[i]), append(b, got[i])
		}
	}
	if len(a) == 0 {
		return 0, 0, 0
	}
	spread := func(l []float64) float64 {
		slices.Sort(l)
		return l[int(0.95*float64(len(l)-1))] - l[int(0.1*float64(len(l)-1))]
	}
	return spread(a), spread(b), len(a)
}

// aloneSpan returns clip c outside its fades, in timeline seconds; ok is false when other sound plays under it or it
// cannot be measured against its source: a retimed clip, a keyed volume, a ducked track, a program with cuts, or less
// than a second.
func aloneSpan(tl *project.Timeline, t *project.PlacedTrack, c *project.PlacedClip) (Span, bool) {
	segs := tl.Segments()
	if c.SoundChanged() || len(c.Volume) > 1 || t.Duck != nil || len(segs) != 1 || segs[0].At != segs[0].From {
		return Span{}, false
	}
	for _, ot := range tl.Tracks {
		for _, o := range ot.Clips {
			if o != c && o.Audio && o.Start < c.End() && c.Start < o.End() {
				return Span{}, false
			}
		}
	}
	fps := float64(tl.FPS)
	s := unfaded(tl, c, Span{From: float64(c.Start) / fps, To: float64(c.End()) / fps})
	return s, s.To-s.From >= compressSpan
}

// checkCompress warns when a clip with `compress` has a level spread in the render that is not at least narrowing dB
// under the spread of its source over the same span. Spans under other sound are counted and left out. A track's
// `compress` is not checked.
func (r *Report) checkCompress(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline) error {
	checked, skipped, warned, silent := 0, 0, 0, 0
	render, err := filepath.Abs(r.File)
	if err != nil {
		return err
	}
	for _, t := range tl.Tracks {
		for _, c := range t.Clips {
			if !c.Audio || c.Compress == nil {
				continue
			}
			s, ok := aloneSpan(tl, t, c)
			if !ok {
				skipped++
				continue
			}
			sourceFrom := float64(c.In-c.Start)/float64(tl.FPS) + s.From + c.SoundOffset
			if sourceFrom < 0 {
				skipped++
				continue
			}
			from, err := blockLevels(ctx, tools, tl.Dir, c.File, sourceFrom, s.To-s.From)
			if err != nil {
				return err
			}
			to, err := blockLevels(ctx, tools, tl.Dir, render, s.From, s.To-s.From)
			if err != nil {
				return err
			}
			src, got, n := levelSpreads(from, to)
			if n == 0 {
				silent++
				continue
			}
			if n < 10 {
				skipped++
				continue
			}
			checked++
			if src-got < narrowing {
				warned++
				r.add(CheckCompress, StatusWarn, "clip %s from %.2fs to %.2fs has a level spread of %.1f dB in the source and %.1f dB in the render; "+
					"compress should narrow it by %g dB or more, so check that the threshold is under the loud part of the clip",
					c.Name(), s.From, s.To, src, got, narrowing)
			}
		}
	}
	if warned == 0 && checked+skipped+silent > 0 {
		r.add(CheckCompress, StatusPass, "%d compressed spans measured, %d not measured: the source is silent, %d left out; "+compressSkips,
			checked, silent, skipped)
	}
	return nil
}
