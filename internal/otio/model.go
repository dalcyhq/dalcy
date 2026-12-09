// Package otio writes a resolved dalcy timeline as an OpenTimelineIO (OTIO) JSON file.
//
// The model holds only the object types the export writes, each with the fields of its OTIO schema version, so that
// encoding/json produces the file. Every time is a frame count at the project's frame rate.
package otio

// Schema names the export writes.
const (
	SchemaTimeline   = "Timeline.1"
	SchemaStack      = "Stack.1"
	SchemaTrack      = "Track.1"
	SchemaClip       = "Clip.1"
	SchemaGap        = "Gap.1"
	SchemaTransition = "Transition.1"
	SchemaExternal   = "ExternalReference.1"
	SchemaMissing    = "MissingReference.1"
	SchemaTime       = "RationalTime.1"
	SchemaRange      = "TimeRange.1"
)

// Track kinds and transition types.
const (
	KindVideo    = "Video"
	KindAudio    = "Audio"
	TypeDissolve = "SMPTE_Dissolve"
	TypeCustom   = "Custom_Transition"
	// MetadataKey holds what dalcy writes that OTIO has no field for.
	MetadataKey = "dalcy"
	// Exporter marks a timeline that Build wrote, in metadata.dalcy.exporter.
	Exporter = "otio"
)

// Metadata is the free-form metadata of an object. Dalcy's own data lives under MetadataKey.
type Metadata map[string]any

// Time is a RationalTime: Value frames at Rate frames per second.
type Time struct {
	Schema string `json:"OTIO_SCHEMA"`
	Rate   int    `json:"rate"`
	Value  int    `json:"value"`
}

// Range is a TimeRange.
type Range struct {
	Schema   string `json:"OTIO_SCHEMA"`
	Start    Time   `json:"start_time"`
	Duration Time   `json:"duration"`
}

// Timeline is the root object. GlobalStart is always null.
type Timeline struct {
	Schema      string   `json:"OTIO_SCHEMA"`
	Name        string   `json:"name"`
	Metadata    Metadata `json:"metadata"`
	GlobalStart *Time    `json:"global_start_time"`
	Tracks      *Stack   `json:"tracks"`
}

// Stack holds the tracks, bottom first.
type Stack struct {
	Schema   string   `json:"OTIO_SCHEMA"`
	Name     string   `json:"name"`
	Metadata Metadata `json:"metadata"`
	Children []*Track `json:"children"`
	Effects  []any    `json:"effects"`
	Markers  []any    `json:"markers"`
	Source   *Range   `json:"source_range"`
}

// Track holds clips, gaps and transitions in order.
type Track struct {
	Schema   string   `json:"OTIO_SCHEMA"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Metadata Metadata `json:"metadata"`
	Children []any    `json:"children"`
	Effects  []any    `json:"effects"`
	Markers  []any    `json:"markers"`
	Source   *Range   `json:"source_range"`
}

// Clip is a piece of media. Media is an ExternalReference or a MissingReference.
type Clip struct {
	Schema   string   `json:"OTIO_SCHEMA"`
	Name     string   `json:"name"`
	Metadata Metadata `json:"metadata"`
	Source   *Range   `json:"source_range"`
	Media    any      `json:"media_reference"`
	Effects  []any    `json:"effects"`
	Markers  []any    `json:"markers"`
}

// Gap is empty time on a track.
type Gap struct {
	Schema   string   `json:"OTIO_SCHEMA"`
	Name     string   `json:"name"`
	Metadata Metadata `json:"metadata"`
	Source   *Range   `json:"source_range"`
	Effects  []any    `json:"effects"`
	Markers  []any    `json:"markers"`
}

// Transition blends the item before it into the one after it. It adds no length to the track.
type Transition struct {
	Schema     string         `json:"OTIO_SCHEMA"`
	Name       string         `json:"name"`
	Metadata   Metadata       `json:"metadata"`
	Type       string         `json:"transition_type"`
	Parameters map[string]any `json:"parameters"`
	In         Time           `json:"in_offset"`
	Out        Time           `json:"out_offset"`
}

// External refers to a media file by URL.
type External struct {
	Schema   string   `json:"OTIO_SCHEMA"`
	Name     string   `json:"name"`
	Metadata Metadata `json:"metadata"`
	URL      string   `json:"target_url"`
	// Available is always null: the file's length is not written.
	Available *Range `json:"available_range"`
}

// Missing stands for a clip that has no file, such as text or a color.
type Missing struct {
	Schema    string   `json:"OTIO_SCHEMA"`
	Name      string   `json:"name"`
	Metadata  Metadata `json:"metadata"`
	Available *Range   `json:"available_range"`
}
