package project

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dalcyhq/dalcy/internal/captions"
)

var fontRe = regexp.MustCompile(`^[A-Za-z0-9 ._/-]+$`)

var languageRe = regexp.MustCompile(`^[a-z]{2,3}$`)

// CheckLanguage reports whether lang is a language code for whisper: two or three lowercase letters. `auto` is not
// one, because whisper then guesses per chunk and can answer in the wrong language.
func CheckLanguage(lang string) error {
	if languageRe.MatchString(lang) && lang != "auto" {
		return nil
	}
	return fmt.Errorf("invalid language %q; write a code such as en or ja (auto is not allowed)", lang)
}

// SpacelessLanguage reports whether the language is written without spaces between words.
func SpacelessLanguage(lang string) bool { return lang == "ja" || lang == "zh" || lang == "yue" }

// cjkFont returns a font family that has the glyphs of lang, "" for a language the default font covers, or an error
// when the language needs a font and fontconfig knows none.
func cjkFont(lang, family string) (string, error) {
	tag := map[string]string{"ja": "ja", "zh": "zh-cn", "yue": "zh-hk", "ko": "ko"}[lang]
	if tag == "" {
		return family, nil
	}
	if family != "" {
		out, _ := exec.Command("fc-list", family+":lang="+tag, "-f", "%{family[0]}\n").Output()
		if strings.TrimSpace(string(out)) == "" {
			return "", fmt.Errorf("font %q is not installed or has no %s glyphs", family, lang)
		}
		return family, nil
	}
	out, _ := exec.Command("fc-list", ":lang="+tag, "-f", "%{family[0]}\n").Output()
	// Prefer a proportional sans face made for this language: "Noto Sans CJK JP" over "Noto Sans Mono CJK KR".
	suffix := map[string]string{"ja": "JP", "zh": "SC", "yue": "HK", "ko": "KR"}[lang]
	best, bestScore := "", -9
	for _, f := range strings.Split(string(out), "\n") {
		if f == "" || strings.ContainsAny(f, `,':\`) {
			continue
		}
		score := 0
		if strings.Contains(f, "Sans") {
			score++
		}
		if strings.Contains(f, "Mono") {
			score -= 2
		}
		if strings.HasSuffix(f, suffix) {
			score += 2
		}
		if score > bestScore {
			best, bestScore = f, score
		}
	}
	if best == "" {
		return "", fmt.Errorf("no installed font has %s glyphs; install one, such as the fonts-noto-cjk package", lang)
	}
	return best, nil
}

// resolveCaptions checks the `captions` field and fills in its defaults.
func (r *resolver) resolveCaptions(tl *Timeline) {
	c := r.file.Captions
	if c == nil {
		return
	}
	p := fieldPath{}.child("captions")
	out := *c
	if out.Size == 0 {
		out.Size = max(1, tl.Height/18)
	}
	if out.Margin == 0 {
		out.Margin = tl.Height / 18
	}
	switch out.Color {
	case "", "white":
		out.Color = "#ffffff"
	case "black":
		out.Color = "#000000"
	}
	if out.Language == "" {
		out.Language = "en"
	}
	var font string
	var ferr error
	// The family goes into an FFmpeg filter, so it is limited to characters that need no escaping.
	if out.Font != "" && !fontRe.MatchString(out.Font) {
		r.d.errorf(CodeInvalid, p.child("font"), "invalid font %q; use letters, digits, space, - . _ and /", out.Font)
		return
	}
	if r.fonts {
		font, ferr = cjkFont(out.Language, out.Font)
	}
	if r.fonts {
		out.Font = font
	}
	lerr := CheckLanguage(out.Language)
	switch {
	case lerr != nil:
		r.d.errorf(CodeInvalid, p.child("language"), "%v", lerr)
	case ferr != nil && c.Font != "":
		r.d.errorf(CodeInvalid, p.child("font"), "%v", ferr)
	case ferr != nil:
		r.d.errorf(CodeInvalid, p.child("language"), "%v", ferr)
	case out.File == "":
		r.d.errorf(CodeRequired, p.child("file"), "write the SRT file to burn in; `dalcy captions` makes one")
	case out.Size < 1 || out.Size > 2000:
		r.d.errorf(CodeInvalid, p.child("size"), "size is in pixels, from 1 to 2000")
	case out.Margin < 0 || out.Margin >= tl.Height:
		r.d.errorf(CodeInvalid, p.child("margin"), "margin is in pixels, from 0 to the picture height")
	case !colorRe.MatchString(out.Color):
		r.d.errorf(CodeInvalid, p.child("color"), "invalid color %q; write #RRGGBB, white or black", c.Color)
	default:
		tl.Captions = &out
		// A missing file is only a warning, so that `dalcy captions` can make it from this project.
		// FFmpeg opens the name as written, so the file looked for and checked here is the one it burns in.
		path := FilePath(r.dir, out.File)
		if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
			r.d.warnf(CodeMediaFile, p.child("file"), "caption file %s is not a readable file; run `dalcy captions`", out.File)
		} else if r.opened(out.File, path); r.fonts {
			// The commands that write caption text load without fonts and must still run over a bad file.
			r.checkCaptionFile(tl, p.child("file"), path)
		}
	}
}

// ProgramSpan moves a span of a clip's media file, in seconds, to the span of the program that plays it, in seconds. The
// span is cut to what the clip plays and what the ops leave; it reports false when nothing is left. A span that an op
// cut in two keeps the program time from its first surviving part to the end of its last. A span with no length is a
// point, which survives when its frame does. Room is the time up to which the clip keeps playing without a cut after
// the span.
func (tl *Timeline) ProgramSpan(c *PlacedClip, from, to float64) (start, end, room float64, ok bool) {
	fps := float64(tl.FPS)
	// where is the program frame, as a fraction, that plays a time of the media file.
	where := func(file float64) float64 { return (file-c.SoundOffset)*fps - float64(c.In) }
	if rt := c.Retime; rt != nil {
		where = func(file float64) float64 { return rt.Pos((file-c.SoundOffset)*fps - float64(c.In)) }
	}
	base := func(file float64) float64 { return float64(c.Start) + where(file) }
	// The clip's last frame may last past the source's out point, which a retimed clip rounds up to; nothing after it plays.
	played := float64(c.End())
	if rt := c.Retime; rt != nil {
		played = math.Min(played, float64(c.Start)+rt.Pos(float64(c.Out-c.In)))
	}
	lo, hi := math.Max(base(from), float64(c.Start)), math.Min(base(to), played)
	// Spans with a length meet the kept parts in half-open intervals, so one that only touches a part's end is out.
	point := to <= from
	if hi < lo || lo >= played || (!point && hi == lo) {
		return 0, 0, 0, false
	}
	start, end = math.Inf(1), math.Inf(-1)
	for _, s := range tl.Segments() {
		a, b := math.Max(lo, float64(s.From)), math.Min(hi, float64(s.To))
		if b < a || (a == b && (!point || a < float64(s.From) || a >= float64(s.To))) {
			continue
		}
		at := float64(s.At) - float64(s.From)
		start, end, ok = math.Min(start, at+a), math.Max(end, at+b), true
		room = at + math.Min(float64(s.To), float64(c.End()))
	}
	return start / fps, end / fps, room / fps, ok
}

// checkCaptionFile refuses a caption file with cues that overlap, end after the program, or use unsupported markup.
func (r *resolver) checkCaptionFile(tl *Timeline, p fieldPath, file string) {
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(file)), ".")
	if format != "srt" && format != "vtt" {
		return
	}
	data, err := os.ReadFile(file)
	if err == nil {
		var cues []captions.Cue
		if cues, err = captions.Parse(data, format); err == nil {
			// The program ends at its last frame, rounded up to a millisecond.
			err = captions.Check(cues, (tl.Frames()*1000+tl.FPS-1)/tl.FPS)
		}
	}
	if err != nil {
		r.d.errorf(CodeInvalid, p, "%v", err)
	}
}
