package inspect

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/dalcyhq/dalcy/internal/compile"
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
	// Language is the spoken language that whisper was told. In Japanese the "words" are whole sentences, because
	// the filter does not split text that has no spaces.
	Language string `json:"language"`
	Words    []Word `json:"words"`
}

var sceneRe = regexp.MustCompile(`lavfi\.scd\.score: (\S+), lavfi\.scd\.time: (\S+)`)

// Scenes returns the cuts of the first picture stream whose scdet score is at least threshold.
func Scenes(ctx context.Context, tools *ffmpeg.Tools, file, workDir string, threshold float64) ([]Scene, error) {
	scratch, err := os.MkdirTemp(workDir, "scenes-")
	if err != nil {
		return nil, err
	}
	log := filepath.Join(scratch, "ffmpeg.log")
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-y", "-i", file, "-map", "0:v:0", "-an",
		"-vf", fmt.Sprintf("setpts=PTS-STARTPTS,scdet=threshold=%g", threshold), "-f", "null", "-"}
	if err := tools.Run(ctx, scratch, args, log, nil); err != nil {
		return nil, err
	}
	scenes := []Scene{}
	err = eachLine(log, func(line string) {
		if g := sceneRe.FindStringSubmatch(line); g != nil {
			scenes = append(scenes, Scene{At: number(g[2]), Score: number(g[1])})
		}
	})
	if err == nil {
		_ = os.RemoveAll(scratch)
	}
	return scenes, err
}

// Silences returns the ranges of the first sound stream that stay below noiseDB for at least min seconds. A
// silence that lasts to the end of the file ends at duration.
func Silences(ctx context.Context, tools *ffmpeg.Tools, file, workDir string, noiseDB, min, duration float64) ([]Span, error) {
	scratch, err := os.MkdirTemp(workDir, "silence-")
	if err != nil {
		return nil, err
	}
	log := filepath.Join(scratch, "ffmpeg.log")
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-y", "-i", file, "-map", "0:a:0", "-vn",
		"-af", fmt.Sprintf("silencedetect=n=%gdB:d=%g", noiseDB, min), "-f", "null", "-"}
	if err := tools.Run(ctx, scratch, args, log, nil); err != nil {
		return nil, err
	}
	spans, from := []Span{}, math.NaN()
	err = eachLine(log, func(line string) {
		if g := silenceStartRe.FindStringSubmatch(line); g != nil {
			from = max(0, number(g[1]))
		} else if g := silenceEndRe.FindStringSubmatch(line); g != nil {
			spans, from = append(spans, Span{From: from, To: number(g[1])}), math.NaN()
		}
	})
	if !math.IsNaN(from) {
		spans = append(spans, Span{From: from, To: duration})
	}
	if err == nil {
		_ = os.RemoveAll(scratch)
	}
	return spans, err
}

// ErrNoWhisper is returned when ffmpeg has no whisper filter.
var ErrNoWhisper = errors.New("this ffmpeg has no `whisper` filter; transcription needs a build made with " +
	"--enable-whisper (see docs/design.md, \"Raw footage\")")

// HasWhisper reports whether ffmpeg has the whisper filter.
func HasWhisper(ctx context.Context, tools *ffmpeg.Tools) bool {
	out, err := exec.CommandContext(ctx, tools.FFmpeg, "-hide_banner", "-filters").Output()
	return err == nil && regexp.MustCompile(`(?m)^\s*\S+\s+whisper\s`).Match(out)
}

// CheckModel reports an English-only model used for another language. A whisper.cpp model file starts with the
// magic "ggml" and the vocabulary size as little-endian 32-bit numbers, and the English-only models have 51864 words
// where the multilingual ones have 51865 or more, so a renamed file is found too. A file that is not a GGML model is
// left to whisper to refuse.
func CheckModel(model, lang string) error {
	if lang == "en" {
		return nil
	}
	f, err := os.Open(model)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var head [8]byte
	if _, err := io.ReadFull(f, head[:]); err != nil || binary.LittleEndian.Uint32(head[:4]) != 0x67676d6c {
		return nil
	}
	if binary.LittleEndian.Uint32(head[4:]) == 51864 {
		return fmt.Errorf("model %s is English-only and cannot read language %q; use a multilingual model such as ggml-small.bin",
			filepath.Base(model), lang)
	}
	return nil
}

// Transcribe returns the words of the first sound stream, with their times, using ffmpeg's whisper filter on the
// CPU. file and model must be absolute. The result is kept in workDir/transcripts, keyed by the content of the file
// and of the model and by the language, and read from there next time.
func Transcribe(ctx context.Context, tools *ffmpeg.Tools, file, model, lang, workDir string, threads int) (*Transcript, error) {
	input, err := fileDigest(file)
	if err != nil {
		return nil, err
	}
	weights, err := modelDigest(model, workDir)
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(input + "\x00" + weights + "\x00" + lang))
	cache := filepath.Join(workDir, "transcripts", hex.EncodeToString(key[:16])+".json")
	if b, err := os.ReadFile(cache); err == nil {
		var t Transcript
		if json.Unmarshal(b, &t) == nil {
			return &t, nil
		}
	}
	if !HasWhisper(ctx, tools) {
		return nil, ErrNoWhisper
	}
	scratch, err := os.MkdirTemp(workDir, "whisper-")
	if err != nil {
		return nil, err
	}
	raw := filepath.Join(scratch, "words.jsonl")
	// max_len=1 makes the filter write one word per entry, with times in milliseconds.
	args := []string{"-hide_banner", "-nostdin", "-nostats", "-y", "-filter_threads", strconv.Itoa(threads), "-i", file,
		"-map", "0:a:0", "-vn", "-af", fmt.Sprintf("whisper=model=%s:language=%s:use_gpu=false:queue=10:max_len=1:"+
			"format=json:destination=%s", compile.Escape(model), lang, compile.Escape(raw)), "-f", "null", "-"}
	if err := tools.Run(ctx, scratch, args, filepath.Join(scratch, "ffmpeg.log"), nil); err != nil {
		return nil, err
	}
	t := &Transcript{File: file, Model: filepath.Base(model), Language: lang, Words: []Word{}}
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
		publish(cache, b)
	}
	_ = os.RemoveAll(scratch)
	return t, nil
}

// publish writes data to path in one step, so that a reader never sees part of it. A failure only costs a rerun.
func publish(path string, data []byte) {
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr != nil || cerr != nil || os.Rename(tmp.Name(), path) != nil {
		_ = os.Remove(tmp.Name())
	}
}

// fileDigest returns the SHA-256 of a file's content.
func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// modelDigest returns fileDigest of a model, remembered under its path, size and modification time because models
// are large.
func modelDigest(path, workDir string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	id := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d", path, st.Size(), st.ModTime().UnixNano()))
	memo := filepath.Join(workDir, "models", hex.EncodeToString(id[:16]))
	if b, err := os.ReadFile(memo); err == nil && len(b) == 64 {
		return string(b), nil
	}
	d, err := fileDigest(path)
	if err == nil {
		publish(memo, []byte(d))
	}
	return d, err
}
