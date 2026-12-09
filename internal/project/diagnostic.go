package project

import (
	"fmt"
	"strings"
)

// Severity tells whether a diagnostic stops a render.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Diagnostic codes. They are stable, so an agent can act on them without parsing messages.
const (
	CodeSyntax         = "syntax"
	CodeUnknownField   = "unknown_field"
	CodeType           = "type"
	CodeVersion        = "version"
	CodeRequired       = "required"
	CodeInvalid        = "invalid"
	CodeTime           = "time"
	CodeOffGrid        = "off_grid"
	CodeUnknownMedia   = "unknown_media"
	CodeMediaFile      = "media_file"
	CodeNoVideo        = "no_video"
	CodeUnknownLength  = "unknown_length"
	CodeNoAudio        = "no_audio"
	CodeTransition     = "transition"
	CodeEffect         = "effect"
	CodeKeyframe       = "keyframe"
	CodeRange          = "range"
	CodeOverlap        = "overlap"
	CodeDuplicateID    = "duplicate_id"
	CodeUnsupported    = "unsupported"
	CodeEmptyTimeline  = "empty_timeline"
	CodeOutputConflict = "output_conflict"
	CodeClipCount      = "clip_count"
)

// Diagnostic is one problem found in a project file. Path names the place in the file, such as
// `tracks[0].clips[2].out`; Line and Column are 1-based and zero when unknown.
type Diagnostic struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	File     string   `json:"file"`
	Path     string   `json:"path,omitempty"`
	Line     int      `json:"line,omitempty"`
	Column   int      `json:"column,omitempty"`
	Message  string   `json:"message"`
}

// String formats the diagnostic as `file:line:col: severity: path: message`.
func (d Diagnostic) String() string {
	var sb strings.Builder
	sb.WriteString(d.File)
	if d.Line > 0 {
		fmt.Fprintf(&sb, ":%d", d.Line)
		if d.Column > 0 {
			fmt.Fprintf(&sb, ":%d", d.Column)
		}
	}
	fmt.Fprintf(&sb, ": %s: ", d.Severity)
	if d.Path != "" {
		sb.WriteString(d.Path)
		sb.WriteString(": ")
	}
	sb.WriteString(d.Message)
	return sb.String()
}

// HasErrors reports whether any diagnostic is an error.
func HasErrors(ds []Diagnostic) bool {
	for _, d := range ds {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}
