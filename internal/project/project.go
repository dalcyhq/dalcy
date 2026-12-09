// Package project loads and validates a dalcy project file, resolves its times to frames and places its clips on
// the timeline.
package project

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// FormatVersion is the only `version:` file format version this build reads.
const FormatVersion = 1

// DefaultFile is the project file name used when none is given.
const DefaultFile = "edit.dalcy.yaml"

// File is the project file as written. Times stay as text here; Resolve turns them into frames.
type File struct {
	Version int               `yaml:"version"`
	Output  Output            `yaml:"output"`
	Media   map[string]string `yaml:"media"`
	Tracks  []Track           `yaml:"tracks"`
	// Ops are edits applied in order to the program the tracks compose.
	Ops []Op `yaml:"ops"`
	// Captions burns the subtitles of an SRT file into the picture.
	Captions *Captions `yaml:"captions"`
}

// Captions names the SRT file to burn in and how it looks. Size is in pixels of the output picture and Margin is the
// distance of the text from the bottom edge.
type Captions struct {
	File   string `yaml:"file"`
	Size   int    `yaml:"size"`
	Color  string `yaml:"color"`
	Margin int    `yaml:"margin"`
	// Language is the spoken language, a code such as en or ja; the default is en.
	Language string `yaml:"language"`
	// Font is a font family. Without it, a CJK Language gets an installed family that has its glyphs, found by Resolve.
	Font string `yaml:"font"`
}

// Op is one edit as written. `range.cut` takes From and To; `layer.add` takes the other fields too.
type Op struct {
	Op      string           `yaml:"op" json:"op"`
	ID      string           `yaml:"id,omitempty" json:"id"`
	From    string           `yaml:"from,omitempty" json:"from"`
	To      string           `yaml:"to,omitempty" json:"to"`
	Effects []map[string]any `yaml:"effects,omitempty" json:"effects"`
	Rect    *Rect            `yaml:"rect,omitempty" json:"rect"`
}

// Rect is a part of the picture in output pixels, from the upper left.
type Rect struct {
	X int `yaml:"x" json:"x"`
	Y int `yaml:"y" json:"y"`
	W int `yaml:"w" json:"w"`
	H int `yaml:"h" json:"h"`
}

// Output holds the render settings.
type Output struct {
	File      string      `yaml:"file"`
	Size      string      `yaml:"size"`
	FPS       int         `yaml:"fps"`
	AudioRate int         `yaml:"audio_rate"`
	Video     VideoOutput `yaml:"video"`
	Audio     AudioOutput `yaml:"audio"`
	// Loudness is the integrated loudness of the mix in LUFS; it turns on two-pass loudness normalization.
	Loudness *float64 `yaml:"loudness"`
	// Limiter holds the peaks of the mix under the true-peak limit.
	Limiter bool `yaml:"limiter"`
}

// VideoOutput holds the video encoder settings.
type VideoOutput struct {
	Codec  string `yaml:"codec"`
	CRF    *int   `yaml:"crf"`
	Preset string `yaml:"preset"`
}

// AudioOutput holds the audio encoder settings.
type AudioOutput struct {
	Codec   string `yaml:"codec"`
	Bitrate string `yaml:"bitrate"`
}

// Track is one track of clips.
type Track struct {
	Name  string `yaml:"name"`
	Kind  string `yaml:"kind"`
	Clips []Clip `yaml:"clips"`
	// Duck lowers the track's sound while the sound of another track plays.
	Duck *Duck `yaml:"duck"`
	// Blend is how an upper video track mixes its colors with the picture below: one of BlendModes, default normal.
	Blend string `yaml:"blend"`
	// Compress evens out the level of the track's sound.
	Compress *CompressSpec `yaml:"compress"`
}

// CompressSpec is `compress: {threshold, ratio, attack, release, makeup}` as written; a nil Threshold or Ratio was left out.
type CompressSpec struct {
	Threshold *float64 `yaml:"threshold"`
	Ratio     *float64 `yaml:"ratio"`
	Attack    *float64 `yaml:"attack"`
	Release   *float64 `yaml:"release"`
	Makeup    *float64 `yaml:"makeup"`
}

// Duck is `duck: {key, amount, attack, release}` of a track as written.
type Duck struct {
	Key     string  `yaml:"key"`
	Amount  float64 `yaml:"amount"`
	Attack  float64 `yaml:"attack"`
	Release float64 `yaml:"release"`
}

// Transition is a clip's transition as written in the project file.
type Transition struct {
	Kind   string `yaml:"kind"`
	Length string `yaml:"length"`
}

// TextStyle is how a text clip's letters look, as written.
type TextStyle struct {
	Font  string `yaml:"font"`
	Size  int    `yaml:"size"`
	Color string `yaml:"color"`
	// Outline, Shadow, Box, Position and Margin style the title's edges and place it; see textstyle.go.
	Outline  *TextOutline `yaml:"outline"`
	Shadow   *TextShadow  `yaml:"shadow"`
	Box      *TextBox     `yaml:"box"`
	Position string       `yaml:"position"`
	Margin   int          `yaml:"margin"`
}

// Clip is one clip as written.
type Clip struct {
	ID    string `yaml:"id"`
	Media string `yaml:"media"`
	In    string `yaml:"in"`
	Out   string `yaml:"out"`
	At    string `yaml:"at"`
	Audio *bool  `yaml:"audio"`
	// Speed is how fast a media clip plays, such as 0.5 or 2; the default is 1.
	Speed any `yaml:"speed"`
	// Seek lets dalcy open the clip's file near the clip's start instead of decoding it from the first frame, when a
	// check shows the same frames. It is for a source known to have one frame format and constant rate from its start.
	Seek bool `yaml:"seek"`
	// Length and Color describe image and color clips.
	Length string `yaml:"length"`
	Color  string `yaml:"color"`
	// Text and Style describe a text clip.
	Text  string     `yaml:"text"`
	Style *TextStyle `yaml:"style"`
	// Volume is the level of the clip's sound, such as `-12dB`, or a list of keys.
	Volume any `yaml:"volume"`
	// Effects is a list of one-entry maps, each naming an effect.
	Effects []map[string]any `yaml:"effects"`
	// Transition blends the clip with the previous clip on its track.
	Transition *Transition `yaml:"transition"`
}

// source holds a decoded project file with its syntax tree, used to find the line of a path.
type source struct {
	name string
	ast  *ast.File
}

// decode parses data strictly. It returns nil and diagnostics when the file cannot be decoded.
func decode(name string, data []byte) (*File, *source, []Diagnostic) {
	src := &source{name: name}
	tree, err := parser.ParseBytes(data, 0)
	if err != nil {
		return nil, src, []Diagnostic{yamlDiagnostic(name, err)}
	}
	src.ast = tree
	if d, ok := renamedVersionKey(name, tree); ok {
		return nil, src, []Diagnostic{d}
	}

	var f File
	if err := yaml.UnmarshalWithOptions(data, &f, yaml.DisallowUnknownField()); err != nil {
		return nil, src, []Diagnostic{yamlDiagnostic(name, err)}
	}
	return &f, src, nil
}

// renamedVersionKey returns the error for a file whose top level has the key `dalcy`, the former name of `version`.
// It runs before the strict decode, which would report the key only as unknown.
func renamedVersionKey(name string, tree *ast.File) (Diagnostic, bool) {
	if len(tree.Docs) == 0 {
		return Diagnostic{}, false
	}
	m, ok := unwrapNode(tree.Docs[0].Body).(ast.MapNode)
	if !ok {
		return Diagnostic{}, false
	}
	for it := m.MapRange(); it.Next(); {
		key, ok := unwrapNode(it.Key()).(*ast.StringNode)
		if !ok || key.Value != "dalcy" {
			continue
		}
		d := Diagnostic{Severity: SeverityError, Code: CodeVersion, File: name, Path: "dalcy",
			Message: fmt.Sprintf("the key `dalcy` was renamed to `version`; change `dalcy: %d` to `version: %d`",
				FormatVersion, FormatVersion)}
		if tk := key.GetToken(); tk != nil && tk.Position != nil {
			d.Line, d.Column = tk.Position.Line, tk.Position.Column
		}
		return d, true
	}
	return Diagnostic{}, false
}

// unwrapNode returns the node under any anchor, tag or explicit `? key` marker around n.
func unwrapNode(n ast.Node) ast.Node {
	for {
		switch v := n.(type) {
		case *ast.AnchorNode:
			n = v.Value
		case *ast.TagNode:
			n = v.Value
		case *ast.MappingKeyNode:
			n = v.Value
		default:
			return n
		}
	}
}

func yamlDiagnostic(name string, err error) Diagnostic {
	d := Diagnostic{Severity: SeverityError, Code: CodeSyntax, File: name, Message: err.Error()}
	var yerr yaml.Error
	if !errors.As(err, &yerr) {
		return d
	}
	d.Message = yerr.GetMessage()
	if tk := yerr.GetToken(); tk != nil && tk.Position != nil {
		d.Line = tk.Position.Line
		d.Column = tk.Position.Column
	}
	var unknown *yaml.UnknownFieldError
	var typeErr *yaml.TypeError
	switch {
	case errors.As(err, &unknown):
		d.Code = CodeUnknownField
	case errors.As(err, &typeErr):
		d.Code = CodeType
	}
	return d
}

// fieldPath names a place in the project file as a list of map keys (string) and list indices (int).
type fieldPath []any

func (p fieldPath) child(key string) fieldPath { return append(append(fieldPath(nil), p...), key) }
func (p fieldPath) index(i int) fieldPath      { return append(append(fieldPath(nil), p...), i) }

// String formats the path as `tracks[0].clips[2].out`.
func (p fieldPath) String() string {
	var sb strings.Builder
	for _, seg := range p {
		switch v := seg.(type) {
		case int:
			sb.WriteString("[" + strconv.Itoa(v) + "]")
		case string:
			if sb.Len() > 0 {
				sb.WriteByte('.')
			}
			sb.WriteString(v)
		}
	}
	return sb.String()
}

// position returns the line and column of the deepest existing node along p.
func (s *source) position(p fieldPath) (int, int) {
	if s == nil || s.ast == nil {
		return 0, 0
	}
	for n := len(p); n > 0; n-- {
		b := (&yaml.PathBuilder{}).Root()
		for _, seg := range p[:n] {
			switch v := seg.(type) {
			case int:
				b = b.Index(uint(v))
			case string:
				b = b.Child(v)
			}
		}
		node, err := b.Build().FilterFile(s.ast)
		if err != nil || node == nil {
			continue
		}
		if tk := node.GetToken(); tk != nil && tk.Position != nil {
			return tk.Position.Line, tk.Position.Column
		}
	}
	return 0, 0
}

// diag builds diagnostics that carry the file name and the line of each path.
type diag struct {
	src *source
	out []Diagnostic
}

func (d *diag) add(sev Severity, code string, p fieldPath, format string, args ...any) {
	line, col := d.src.position(p)
	d.out = append(d.out, Diagnostic{
		Severity: sev, Code: code, File: d.src.name, Path: p.String(),
		Line: line, Column: col, Message: fmt.Sprintf(format, args...),
	})
}

func (d *diag) errorf(code string, p fieldPath, format string, args ...any) {
	d.add(SeverityError, code, p, format, args...)
}

func (d *diag) warnf(code string, p fieldPath, format string, args ...any) {
	d.add(SeverityWarning, code, p, format, args...)
}
