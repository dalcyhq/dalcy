package otio

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/dalcyhq/dalcy/internal/project"
)

// Summary says what Build wrote and what it could not carry.
type Summary struct {
	Tracks      int
	Clips       int
	Transitions int
	// Warnings name each clip's settings that are kept as metadata and each transition that is not a standard one.
	Warnings []string
}

// Build turns tl into an OTIO timeline named name. It returns an error for a project it cannot map exactly: one with
// ops, or a clip whose speed changes its length. tl must not be nil.
func Build(tl *project.Timeline, name string) (*Timeline, *Summary, error) {
	if len(tl.Steps) > 0 {
		return nil, nil, fmt.Errorf("the project has ops, which the export does not carry yet")
	}
	sum := &Summary{}
	stack := &Stack{Schema: SchemaStack, Name: "tracks", Metadata: Metadata{}, Children: []*Track{}, Effects: []any{}, Markers: []any{}}
	b := &builder{tl: tl, sum: sum}
	for _, t := range tl.Tracks {
		track, err := b.track(t)
		if err != nil {
			return nil, nil, err
		}
		stack.Children = append(stack.Children, track)
		sum.Tracks++
	}
	meta := Metadata{MetadataKey: map[string]any{"exporter": Exporter, "revision": tl.Revision, "size": fmt.Sprintf("%dx%d", tl.Width, tl.Height)}}
	return &Timeline{Schema: SchemaTimeline, Name: name, Metadata: meta, Tracks: stack}, sum, nil
}

type builder struct {
	tl  *project.Timeline
	sum *Summary
}

func (b *builder) time(frames int) Time {
	return Time{Schema: SchemaTime, Rate: b.tl.FPS, Value: frames}
}

func (b *builder) rng(start, duration int) *Range {
	return &Range{Schema: SchemaRange, Start: b.time(start), Duration: b.time(duration)}
}

func (b *builder) warn(format string, args ...any) {
	b.sum.Warnings = append(b.sum.Warnings, fmt.Sprintf(format, args...))
}

// track lays out the clips of t. A clip that a transition follows ends where the next clip starts, and the transition
// reaches out_offset frames past that cut over the clip's remaining source (its handle), which is what the two clips
// do together in dalcy. The track keeps its length.
func (b *builder) track(t *project.PlacedTrack) (*Track, error) {
	kind := KindVideo
	if t.Kind == project.KindAudio {
		kind = KindAudio
	}
	out := &Track{Schema: SchemaTrack, Name: t.Name, Kind: kind, Metadata: Metadata{}, Children: []any{}, Effects: []any{}, Markers: []any{}}
	cursor := 0
	for i, c := range t.Clips {
		if c.Start > cursor {
			out.Children = append(out.Children, &Gap{
				Schema: SchemaGap, Metadata: Metadata{}, Source: b.rng(0, c.Start-cursor), Effects: []any{}, Markers: []any{},
			})
		}
		if c.Overlap > 0 {
			out.Children = append(out.Children, b.transition(c))
			b.sum.Transitions++
		}
		if c.Retime != nil && c.Retime.Frames != c.Out-c.In {
			return nil, fmt.Errorf("clip %s has a speed that changes its length; the export does not carry speed yet", c.Name())
		}
		end := c.End()
		if i+1 < len(t.Clips) && t.Clips[i+1].Overlap > 0 {
			end = t.Clips[i+1].Start
		}
		if end <= c.Start {
			return nil, fmt.Errorf("clip %s is wholly inside a transition, which OTIO cannot show as an item", c.Name())
		}
		clip, err := b.clip(c, end-c.Start)
		if err != nil {
			return nil, err
		}
		out.Children = append(out.Children, clip)
		b.sum.Clips++
		cursor = end
	}
	if d := t.Duck; d != nil {
		out.Metadata[MetadataKey] = map[string]any{"duck": map[string]any{
			"key": b.tl.Tracks[d.Key].Name, "amount_db": d.Amount, "attack_ms": d.Attack, "release_ms": d.Release,
		}}
		b.warn("track %s: duck kept in metadata.dalcy, not as an OTIO effect", t.Name)
	}
	return out, nil
}

func (b *builder) transition(c *project.PlacedClip) *Transition {
	tr := &Transition{
		Schema: SchemaTransition, Name: c.Name() + " " + c.Transition, Metadata: Metadata{},
		Type: TypeDissolve, Parameters: map[string]any{}, In: b.time(0), Out: b.time(c.Overlap),
	}
	if c.Transition != "dissolve" {
		tr.Type = TypeCustom
		tr.Metadata[MetadataKey] = map[string]any{"kind": c.Transition}
		b.warn("clip %s: %s is written as Custom_Transition with the kind in metadata.dalcy; OTIO has no standard wipe", c.Name(), c.Transition)
	}
	return tr
}

func (b *builder) clip(c *project.PlacedClip, duration int) (*Clip, error) {
	meta, kept := b.clipMetadata(c)
	if len(kept) > 0 {
		b.warn("clip %s: %s kept in metadata.dalcy, not as OTIO effects", c.Name(), strings.Join(kept, ", "))
	}
	ref, err := b.reference(c)
	if err != nil {
		return nil, err
	}
	return &Clip{
		Schema: SchemaClip, Name: c.Name(), Metadata: Metadata{MetadataKey: meta}, Source: b.rng(c.In, duration),
		Media: ref, Effects: []any{}, Markers: []any{},
	}, nil
}

func (b *builder) reference(c *project.PlacedClip) (any, error) {
	if c.Kind != project.ClipMedia && c.Kind != project.ClipImage {
		return &Missing{Schema: SchemaMissing, Name: string(c.Kind), Metadata: Metadata{}}, nil
	}
	path := c.File
	if !filepath.IsAbs(path) {
		path = filepath.Join(b.tl.Dir, path)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	return &External{Schema: SchemaExternal, Name: c.Media, Metadata: Metadata{}, URL: u.String()}, nil
}
