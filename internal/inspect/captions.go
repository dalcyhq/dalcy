package inspect

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// Caption line limits: a line breaks at a pause, at this many characters, or at this many seconds.
const (
	captionPause = 0.6
	captionChars = 42
	captionLong  = 5.0
	captionShort = 0.4
)

// Line is one caption, with its times in the program in seconds.
type Line struct {
	From, To float64
	Text     string
}

// CaptionLines turns the words of each clip's media file into lines at program time. words is keyed by the clip's
// File. Words a clip does not play, words an op cut away, and sound notes such as [MUSIC] are left out. A line ends
// no later than the picture, the end of its clip, or the next cut after its last word.
func CaptionLines(tl *project.Timeline, words map[string][]Word) []Line {
	type timed struct {
		from, to, limit float64
		text            string
	}
	var all []timed
	fps := float64(tl.FPS)
	for _, c := range tl.Clips() {
		if c.Kind != project.ClipMedia || !c.Audio {
			continue
		}
		picture := float64(tl.Frames()) / fps
		for _, w := range words[c.File] {
			if strings.HasPrefix(w.Text, "[") || strings.HasSuffix(w.Text, "]") || strings.HasPrefix(w.Text, "(") {
				continue
			}
			// Speech in sound that runs past the picture has no caption.
			if from, to, room, ok := tl.ProgramSpan(c, w.From, w.To); ok && from < picture {
				all = append(all, timed{from, min(to, picture), min(room, picture), w.Text})
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].from < all[j].from })
	var lines []Line
	var limits []float64
	for _, w := range all {
		if n := len(lines) - 1; n >= 0 {
			l := &lines[n]
			if w.from-l.To <= captionPause && len(l.Text)+1+len(w.text) <= captionChars && w.to-l.From <= captionLong {
				l.Text, l.To, limits[n] = l.Text+" "+w.text, max(l.To, w.to), w.limit
				continue
			}
		}
		lines, limits = append(lines, Line{From: w.from, To: w.to, Text: w.text}), append(limits, w.limit)
	}
	for i := range lines {
		lines[i].To = min(max(lines[i].To, lines[i].From+captionShort), limits[i])
		if i+1 < len(lines) {
			lines[i].To = min(lines[i].To, lines[i+1].From)
		}
	}
	return lines
}

// WriteSRT writes the lines as an SubRip file.
func WriteSRT(w io.Writer, lines []Line) error {
	for i, l := range lines {
		blank := "\n"
		if i == 0 {
			blank = ""
		}
		if _, err := fmt.Fprintf(w, "%s%d\n%s --> %s\n%s\n", blank, i+1, srtTime(l.From), srtTime(l.To), l.Text); err != nil {
			return err
		}
	}
	return nil
}

func srtTime(s float64) string {
	ms := int(s*1000 + 0.5)
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}
