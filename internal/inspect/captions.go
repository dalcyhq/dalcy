package inspect

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/dalcyhq/dalcy/internal/project"
)

// Caption line limits: a line breaks at a pause, at this many characters, or at this many seconds.
const (
	captionPause = 0.6
	captionChars = 42
	captionLong  = 5.0
	captionShort = 0.4
	// captionWide is the line length, in characters, of a language written without spaces.
	captionWide = 20
)

// Line is one caption, with its times in the program in seconds.
type Line struct {
	From, To float64
	Text     string
}

// CaptionLines turns the words of each clip's media file into lines at program time. words is keyed by the clip's
// File. Words a clip does not play, words an op cut away, and sound notes such as [MUSIC] are left out. A line ends
// no later than the picture, the end of its clip, or the next cut after its last word. In a language written without
// spaces, the entries are sentences: they are joined with no space and a long one is split into lines of at most
// 20 characters, each timed by its share of the characters. A line never goes on after a 。.
func CaptionLines(tl *project.Timeline, words map[string][]Word, lang string) []Line {
	type timed struct {
		from, to, limit float64
		text            string
	}
	var all []timed
	wide := project.SpacelessLanguage(lang)
	join, limit := " ", captionChars
	if wide {
		join, limit = "", captionWide
	}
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
			// A long sentence is cut in file time, so that a cut or the clip's start removes only the lines it covers.
			parts := []Word{w}
			if rs := []rune(w.Text); wide && len(rs) > captionWide {
				parts = nil
				for _, cut := range splitWide(rs) {
					parts = append(parts, Word{From: w.From + (w.To-w.From)*float64(cut[0])/float64(len(rs)),
						To: w.From + (w.To-w.From)*float64(cut[1])/float64(len(rs)), Text: string(rs[cut[0]:cut[1]])})
				}
			}
			for _, p := range parts {
				if from, to, room, ok := tl.ProgramSpan(c, p.From, p.To); ok && from < picture { // speech in sound that runs past the picture has no caption
					all = append(all, timed{from, min(to, picture), min(room, picture), p.Text})
				}
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].from < all[j].from })
	var lines []Line
	var limits []float64
	for _, w := range all {
		if n := len(lines) - 1; n >= 0 {
			l := &lines[n]
			if w.from-l.To <= captionPause && !strings.HasSuffix(l.Text, "。") && utf8.RuneCountInString(l.Text+join+w.text) <= limit && w.to-l.From <= captionLong {
				l.Text, l.To, limits[n] = l.Text+join+w.text, max(l.To, w.to), w.limit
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

// splitWide returns the [from, to) rune ranges of text cut into lines of at most captionWide characters, as even as
// it can, moving a cut up to four characters to follow a 、 or 。 when one is near.
func splitWide(text []rune) [][2]int {
	parts := (len(text) + captionWide - 1) / captionWide
	size := (len(text) + parts - 1) / parts
	var cuts [][2]int
	start := 0
	for len(text)-start > captionWide {
		end := start + size
	search:
		for d := 0; d <= 4; d++ {
			for _, at := range []int{end + d, end - d} {
				if at > start && at-start <= captionWide && len(text)-at <= captionWide*(parts-len(cuts)-1) && at < len(text) && (text[at-1] == '、' || text[at-1] == '。') {
					end = at
					break search
				}
			}
		}
		cuts, start = append(cuts, [2]int{start, end}), end
	}
	return append(cuts, [2]int{start, len(text)})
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
