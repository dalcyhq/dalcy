package inspect

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

const (
	// FillerGap is the quiet needed on both sides to check a sound on its own.
	FillerGap = 0.16
	fillerPad = 0.04
)

var fillerWords = map[string][]string{
	"en": {"um", "umm", "ummm", "uh", "uhh", "uhhh", "hmm", "hmmm", "hm", "er", "err", "erm"},
	"ja": {"えー", "えーー", "ええと", "えっと", "えーと", "あの", "あのー", "あのーー", "うーん", "うーーん",
		"うぅん", "う~ん", "う〜ん", "う～ん", "んー", "エー", "エッと", "あのぉ"},
}

func HasFillerWords(lang string) bool { return len(fillerWords[lang]) != 0 }

func fillerDelimiter(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) }

func isFiller(text, lang string, isolated bool) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if strings.HasPrefix(text, "[") || strings.HasPrefix(text, "(") ||
		strings.HasPrefix(text, "（") || strings.HasPrefix(text, "［") {
		return false
	}
	list := fillerWords[lang]
	if slices.Contains(list, strings.TrimFunc(text, fillerDelimiter)) {
		return true
	}
	if !isolated {
		return false
	}
	words := strings.FieldsFunc(text, fillerDelimiter)
	return len(words) > 0 && !slices.ContainsFunc(words, func(word string) bool { return !slices.Contains(list, word) })
}

// Fillers finds timed filler words and checks short sounds bounded by quiet with a second transcription.
// The second pass supplies timing where a sentence shares one transcript entry.
func Fillers(ctx context.Context, tools *ffmpeg.Tools, file, model, lang, work string, threads int,
	clip Span, quiet []Span) ([]Span, error) {
	t, err := Transcribe(ctx, tools, file, model, lang, work, threads)
	if err != nil {
		return nil, err
	}
	cuts := wordFillers(t.Words, lang)
	quiet = slices.DeleteFunc(slices.Clone(quiet), func(s Span) bool { return s.To-s.From+1e-9 < FillerGap })
	var scratch string
	for i := 1; i < len(quiet); i++ {
		left, right := quiet[i-1], quiet[i]
		from, to := left.To, right.From
		if to-from < 0.12 || to-from > 0.95 || from < clip.From || to > clip.To {
			continue
		}
		if scratch == "" {
			scratch, err = os.MkdirTemp(work, "tighten-")
			if err != nil {
				return nil, err
			}
			defer func() { _ = os.Remove(scratch) }()
		}
		// Include quiet before and after the sound so Whisper hears its complete onset and tail.
		start, end := max(left.From, from-0.22), min(right.To, to+0.22)
		match, err := isolatedFiller(ctx, tools, file, model, lang, scratch, work, threads, start, end)
		if err != nil {
			return nil, err
		}
		if match {
			cuts = append(cuts, Span{From: from - 0.03, To: to + 0.03})
		}
	}
	return cuts, nil
}

func wordFillers(words []Word, lang string) []Span {
	var cuts []Span
	for i := 0; i < len(words); i++ {
		if !isFiller(words[i].Text, lang, false) {
			continue
		}
		from, to := words[i].From, words[i].To
		if i > 0 {
			from = max(from, words[i-1].To)
		}
		for i+1 < len(words) && words[i+1].From <= to+fillerPad && isFiller(words[i+1].Text, lang, false) {
			i++
			to = max(to, words[i].To)
		}
		if i+1 < len(words) {
			to = min(to, words[i+1].From)
		}
		if to-from > 2*fillerPad {
			cuts = append(cuts, Span{From: from + fillerPad, To: to - fillerPad})
		}
	}
	return cuts
}

func isolatedFiller(ctx context.Context, tools *ffmpeg.Tools, file, model, lang, scratch, work string,
	threads int, from, to float64) (bool, error) {
	wav := filepath.Join(scratch, "sound.wav")
	log := filepath.Join(scratch, "ffmpeg.log")
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-y", "-ss", fmt.Sprintf("%.6f", from),
		"-i", file, "-map", "0:a:0", "-vn", "-t", fmt.Sprintf("%.6f", to-from), "-ac", "1", "-ar", "16000", wav}
	defer func() { _ = os.Remove(wav) }()
	if err := tools.Run(ctx, scratch, args, log, nil); err != nil {
		return false, err
	}
	_ = os.Remove(log)
	t, err := Transcribe(ctx, tools, wav, model, lang, work, threads)
	if err != nil {
		return false, err
	}
	return len(t.Words) > 0 && !slices.ContainsFunc(t.Words, func(w Word) bool { return !isFiller(w.Text, lang, true) }), nil
}
