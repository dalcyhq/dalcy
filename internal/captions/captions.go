// Package captions reads SubRip (.srt) and WebVTT (.vtt) caption files, refuses what it cannot render faithfully, and
// writes the cues back as a clean SubRip file.
package captions

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Cue is one caption. From and To are milliseconds from the start of the program.
type Cue struct {
	// Number is the cue's place in the file, from 1. Line is the file line where the cue's block starts.
	Number, Line int
	From, To     int
	Text         string
}

// Error is a refusal. It names the cue and the line of the source file, so that the file can be fixed.
type Error struct {
	Cue, Line int
	Msg       string
}

func (e *Error) Error() string {
	if e.Cue == 0 {
		return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
	}
	return fmt.Sprintf("cue %d (line %d): %s", e.Cue, e.Line, e.Msg)
}

var (
	srtTimeRe = regexp.MustCompile(`^(\d{2}):([0-5]\d):([0-5]\d),(\d{3})$`)
	vttTimeRe = regexp.MustCompile(`^(?:(\d{2}):)?([0-5]\d):([0-5]\d)\.(\d{3})$`)
	tagRe     = regexp.MustCompile(`<[^>]*>|<`)
	okTags    = map[string]struct{}{"<i>": {}, "</i>": {}, "<b>": {}, "</b>": {}, "<u>": {}, "</u>": {}}
)

// Parse reads a file in the given format, "srt" or "vtt". It stops at the first thing it will not render: a bad time,
// an empty cue, a cue that ends before it starts, or any markup other than <i>, <b> and <u>. A leading byte order
// mark is dropped; anything but valid UTF-8 is refused.
func Parse(data []byte, format string) ([]Cue, error) {
	if !utf8.Valid(data) {
		return nil, &Error{Line: 1, Msg: "the file is not valid UTF-8"}
	}
	vtt := format == "vtt"
	if !vtt && format != "srt" {
		return nil, fmt.Errorf("unknown caption format %q; use srt or vtt", format)
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	start := 0
	if vtt {
		head := lines[0]
		if head != "WEBVTT" && !strings.HasPrefix(head, "WEBVTT ") && !strings.HasPrefix(head, "WEBVTT\t") {
			return nil, &Error{Line: 1, Msg: "a WebVTT file starts with WEBVTT"}
		}
		start = 1
	}
	var cues []Cue
	for i := start; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		// A block runs to the next blank line.
		j := i
		for j < len(lines) && strings.TrimSpace(lines[j]) != "" {
			j++
		}
		block := lines[i:j]
		first := i + 1
		i = j
		if vtt {
			switch w := strings.Fields(block[0])[0]; w {
			case "NOTE":
				continue
			case "STYLE", "REGION":
				return nil, &Error{Line: first, Msg: w + " blocks are not supported"}
			}
		}
		cue, err := parseBlock(block, first, len(cues)+1, vtt)
		if err != nil {
			return nil, err
		}
		cues = append(cues, cue)
	}
	if len(cues) == 0 {
		return nil, &Error{Line: 1, Msg: "the file has no cues"}
	}
	return cues, nil
}

func parseBlock(block []string, first, n int, vtt bool) (Cue, error) {
	fail := func(line int, format string, args ...any) (Cue, error) {
		return Cue{}, &Error{Cue: n, Line: line, Msg: fmt.Sprintf(format, args...)}
	}
	at := 0
	// SubRip numbers each cue. WebVTT has an optional identifier, which is any line before the one with the times.
	if !strings.Contains(block[0], "-->") {
		if !vtt {
			if _, err := strconv.Atoi(strings.TrimSpace(block[0])); err != nil {
				return fail(first, "expected the cue number, found %q", block[0])
			}
		}
		at = 1
	}
	if at >= len(block) || !strings.Contains(block[at], "-->") {
		return fail(first+at, "expected a line with the times, as `00:00:01,000 --> 00:00:02,000`")
	}
	from, to, err := parseTimes(block[at], vtt)
	if err != nil {
		return fail(first+at, "%v", err)
	}
	if to <= from {
		return fail(first+at, "the cue ends at or before it starts")
	}
	text := strings.Join(block[at+1:], "\n")
	if text == "" {
		return fail(first+at, "the cue has no text")
	}
	if strings.Contains(text, `{\`) {
		return fail(first+at+1, "ASS override tags such as {\\an8} are not supported")
	}
	for _, tag := range tagRe.FindAllString(text, -1) {
		if _, ok := okTags[tag]; !ok {
			return fail(first+at+1, "unknown tag %s; only <i>, <b> and <u> are supported", tag)
		}
	}
	// Only printable text is drawn faithfully; control, format and unassigned characters can make FFmpeg drop the cue.
	line := first + at + 1
	for _, r := range text {
		if r == '\n' {
			line++
		} else if r != '\t' && r != '\u00a0' && !unicode.IsPrint(r) {
			return fail(line, "the text has the unsupported character U+%04X; only printable characters, no-break space, tab and newline are allowed", r)
		}
	}
	// SubRip has no character references, so a WebVTT file's &amp; or &lt; would be drawn as written. They are refused.
	if vtt && strings.Contains(text, "&") {
		return fail(first+at+1, "WebVTT character references are not supported, so the text may not contain &")
	}
	return Cue{Number: n, Line: first, From: from, To: to, Text: text}, nil
}

func parseTimes(s string, vtt bool) (int, int, error) {
	a, b, _ := strings.Cut(s, "-->")
	// Anything after the end time, such as WebVTT cue settings, would change the picture, so it is refused.
	to := strings.Fields(b)
	if len(to) != 1 {
		return 0, 0, fmt.Errorf("expected one end time after -->, found %q", strings.TrimSpace(b))
	}
	from, err := parseTime(strings.TrimSpace(a), vtt)
	if err != nil {
		return 0, 0, err
	}
	end, err := parseTime(to[0], vtt)
	return from, end, err
}

func parseTime(s string, vtt bool) (int, error) {
	re, form := srtTimeRe, "HH:MM:SS,mmm"
	if vtt {
		re, form = vttTimeRe, "[HH:]MM:SS.mmm"
	}
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("invalid time %q; write %s", s, form)
	}
	num := func(v string) int { n, _ := strconv.Atoi(v); return n }
	return ((num(m[1])*60+num(m[2]))*60+num(m[3]))*1000 + num(m[4]), nil
}

// Check refuses cues that overlap or that end after end, the length of the program in milliseconds. A cue may start
// where the one before it ends. The cues must be in time order.
func Check(cues []Cue, end int) error {
	for i, c := range cues {
		if i > 0 && c.From < cues[i-1].To {
			return &Error{Cue: c.Number, Line: c.Line, Msg: fmt.Sprintf("the cue starts at %s, before cue %d ends at %s",
				formatTime(c.From), cues[i-1].Number, formatTime(cues[i-1].To))}
		}
		if c.To > end {
			return &Error{Cue: c.Number, Line: c.Line, Msg: fmt.Sprintf("the cue ends at %s, after the program ends at %s",
				formatTime(c.To), formatTime(end))}
		}
	}
	return nil
}

// WriteSRT writes the cues as a SubRip file, numbered from 1.
func WriteSRT(w io.Writer, cues []Cue) error {
	for i, c := range cues {
		blank := "\n"
		if i == 0 {
			blank = ""
		}
		if _, err := fmt.Fprintf(w, "%s%d\n%s --> %s\n%s\n", blank, i+1, formatTime(c.From), formatTime(c.To), c.Text); err != nil {
			return err
		}
	}
	return nil
}

func formatTime(ms int) string {
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}
