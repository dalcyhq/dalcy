package inspect

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
)

// Scene is a cut that scdet found in raw footage.
type Scene struct {
	At    float64 `json:"at"`
	Score float64 `json:"score"`
}

// Word is one word of a transcript, with its time in the file in seconds.
type Word struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
	Text string  `json:"text"`
}

// Transcript is the words of one file.
type Transcript struct {
	File  string `json:"file"`
	Model string `json:"model"`
	Words []Word `json:"words"`
}

var sceneRe = regexp.MustCompile(`lavfi\.scd\.score: (\S+), lavfi\.scd\.time: (\S+)`)

// Scenes returns the cuts of the first picture stream whose scdet score is at least threshold.
func Scenes(ctx context.Context, tools *ffmpeg.Tools, file, workDir string, threshold float64) ([]Scene, error) {
	log := filepath.Join(workDir, "scenes.log")
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-y", "-i", file, "-map", "0:v:0", "-an",
		"-vf", fmt.Sprintf("setpts=PTS-STARTPTS,scdet=threshold=%g", threshold), "-f", "null", "-"}
	if err := tools.Run(ctx, workDir, args, log, nil); err != nil {
		return nil, err
	}
	scenes := []Scene{}
	err := eachLine(log, func(line string) {
		if g := sceneRe.FindStringSubmatch(line); g != nil {
			scenes = append(scenes, Scene{At: number(g[2]), Score: number(g[1])})
		}
	})
	return scenes, err
}

// Silences returns the ranges of the first sound stream that stay below noiseDB for at least min seconds. A
// silence that lasts to the end of the file ends at duration.
func Silences(ctx context.Context, tools *ffmpeg.Tools, file, workDir string, noiseDB, min, duration float64) ([]Span, error) {
	log := filepath.Join(workDir, "silence.log")
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-y", "-i", file, "-map", "0:a:0", "-vn",
		"-af", fmt.Sprintf("silencedetect=n=%gdB:d=%g", noiseDB, min), "-f", "null", "-"}
	if err := tools.Run(ctx, workDir, args, log, nil); err != nil {
		return nil, err
	}
	spans, from := []Span{}, math.NaN()
	err := eachLine(log, func(line string) {
		if g := silenceStartRe.FindStringSubmatch(line); g != nil {
			from = max(0, number(g[1]))
		} else if g := silenceEndRe.FindStringSubmatch(line); g != nil {
			spans, from = append(spans, Span{From: from, To: number(g[1])}), math.NaN()
		}
	})
	if !math.IsNaN(from) {
		spans = append(spans, Span{From: from, To: duration})
	}
	return spans, err
}

// Transcribe returns the words of the first sound stream, with their times, using ffmpeg's whisper filter on the
// CPU. The result is kept in workDir/transcripts, keyed by the file and the model, and read from there next time.
func Transcribe(ctx context.Context, tools *ffmpeg.Tools, file, model, workDir string, threads int) (*Transcript, error) {
	st, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d\x00%s", file, st.Size(), st.ModTime().UnixNano(), model))
	cache := filepath.Join(workDir, "transcripts", hex.EncodeToString(key[:16])+".json")
	if b, err := os.ReadFile(cache); err == nil {
		var t Transcript
		if json.Unmarshal(b, &t) == nil {
			return &t, nil
		}
	}
	raw := filepath.Join(workDir, "whisper.jsonl")
	// max_len=1 makes the filter write one word per entry, with times in milliseconds.
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-y", "-filter_threads", strconv.Itoa(threads), "-i", file,
		"-map", "0:a:0", "-vn", "-af", fmt.Sprintf("whisper=model=%s:language=en:use_gpu=false:queue=10:max_len=1:"+
			"format=json:destination=%s", escapeValue(model), escapeValue(raw)), "-f", "null", "-"}
	if err := tools.Run(ctx, workDir, args, filepath.Join(workDir, "whisper.log"), nil); err != nil {
		return nil, err
	}
	t := &Transcript{File: file, Model: filepath.Base(model), Words: []Word{}}
	f, err := os.Open(raw)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e struct {
			Start, End float64
			Text       string
		}
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Text != "" {
			t.Words = append(t.Words, Word{From: e.Start / 1000, To: e.End / 1000, Text: e.Text})
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if b, err := json.Marshal(t); err == nil {
		if os.MkdirAll(filepath.Dir(cache), 0o755) == nil {
			_ = os.WriteFile(cache, b, 0o644)
		}
	}
	return t, nil
}

// escapeValue protects a path inside a filter option.
func escapeValue(s string) string {
	return regexp.MustCompile(`[\\':,]`).ReplaceAllString(s, `\$0`)
}
