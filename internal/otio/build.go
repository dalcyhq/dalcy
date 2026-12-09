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

// Build turns tl into an OTIO timeline named name. It returns an error for a project it cannot map exactly: a clip
// whose speed changes its length, or a cut that falls inside a transition. tl must not be nil.
//
// The tracks are the program the ops leave: every `range.cut` removes its frames from every track. The picture
// layers of `layer.add` ops are kept in metadata.dalcy.ops.
func Build(tl *project.Timeline, name string) (*Timeline, *Summary, error) {
	sum := &Summary{}
	stack := &Stack{Schema: SchemaStack, Name: "tracks", Metadata: Metadata{}, Children: []*Track{}, Effects: []any{}, Markers: []any{}}
	b := &builder{tl: tl, sum: sum, segments: tl.Segments()}
	add := func(t *project.PlacedTrack, kind, name string, clips []*project.PlacedClip, p part) error {
		track, err := b.track(t, kind, name, clips, p)
		if err != nil {
			return err
		}
		stack.Children = append(stack.Children, track)
		sum.Tracks++
		return nil
	}
	for _, t := range tl.Tracks {
		for i, c := range t.Clips {
			if i > 0 && c.Overlap > 0 && t.Clips[i-1].Audio != c.Audio {
				return nil, nil, fmt.Errorf("the blend from clip %s to clip %s joins a clip with sound to one without; OTIO would lose the sound fade", t.Clips[i-1].Name(), c.Name())
			}
		}
	}
	for _, t := range tl.Tracks {
		kind, p := KindVideo, picture
		if t.Kind == project.KindAudio {
			kind, p = KindAudio, sound
		}
		if err := add(t, kind, t.Name, t.Clips, p); err != nil {
			return nil, nil, err
		}
	}
	// The sound of a video track's clips goes on an audio track of its own, as an NLE expects.
	for _, t := range tl.Tracks {
		if t.Kind != project.KindVideo {
			continue
		}
		if linked := linkedSound(t.Clips); len(linked) > 0 {
			if err := add(t, KindAudio, t.Name+" sound", linked, sound); err != nil {
				return nil, nil, err
			}
		}
	}
	meta := map[string]any{"exporter": Exporter, "revision": tl.Revision, "size": fmt.Sprintf("%dx%d", tl.Width, tl.Height)}
	if ops := b.ops(); len(ops) > 0 {
		meta["ops"] = ops
	}
	return &Timeline{Schema: SchemaTimeline, Name: name, Metadata: Metadata{MetadataKey: meta}, Tracks: stack}, sum, nil
}

// linkedSound returns the clips of a video track that play their sound. A clip keeps its blend from the previous clip
// only when that clip plays sound too.
func linkedSound(clips []*project.PlacedClip) []*project.PlacedClip {
	var out []*project.PlacedClip
	for i, c := range clips {
		if !c.Audio {
			continue
		}
		cp := *c
		if i == 0 || !clips[i-1].Audio {
			cp.Overlap = 0
		}
		out = append(out, &cp)
	}
	return out
}

type builder struct {
	tl  *project.Timeline
	sum *Summary
	// segments are the runs of the composed tracks that the program shows.
	segments []project.Segment
}

// span is an item at its place on the track before any cut. A transition has no length: it sits at the start of
// the clip it leads into, and covers the next out_offset frames.
type span struct {
	start, frames int
	item          any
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

// track lays out the clips of one track. A clip that a transition follows ends where the next clip starts, and the
// transition reaches out_offset frames past that cut over the clip's remaining source (its handle), which is what the
// two clips do together in dalcy. The track keeps its length.
func (b *builder) track(t *project.PlacedTrack, kind, name string, clips []*project.PlacedClip, p part) (*Track, error) {
	var spans []span
	cursor := 0
	for i, c := range clips {
		if c.Start > cursor {
			spans = append(spans, span{start: cursor, frames: c.Start - cursor, item: &Gap{
				Schema: SchemaGap, Metadata: Metadata{}, Effects: []any{}, Markers: []any{},
			}})
		}
		if c.Overlap > 0 {
			spans = append(spans, span{start: c.Start, item: b.transition(c, t.Kind == project.KindVideo && p == sound)})
		}
		if c.Pitch != nil {
			return nil, fmt.Errorf("clip %s has a pitch effect; the export does not carry pitch yet", c.Name())
		}
		if c.Retime != nil && c.Retime.Frames != c.Out-c.In {
			return nil, fmt.Errorf("clip %s has a speed that changes its length; the export does not carry speed yet", c.Name())
		}
		end := c.End()
		if i+1 < len(clips) && clips[i+1].Overlap > 0 {
			end = clips[i+1].Start
		}
		if end <= c.Start {
			return nil, fmt.Errorf("clip %s is wholly inside a transition, which OTIO cannot show as an item", c.Name())
		}
		clip, err := b.clip(c, end-c.Start, p)
		if err != nil {
			return nil, err
		}
		spans = append(spans, span{start: c.Start, frames: end - c.Start, item: clip})
		cursor = end
	}
	children, err := b.slice(spans)
	if err != nil {
		return nil, err
	}
	out := &Track{Schema: SchemaTrack, Name: name, Kind: kind, Metadata: Metadata{}, Children: children, Effects: []any{}, Markers: []any{}}
	if d := t.Duck; d != nil && p == sound {
		out.Metadata[MetadataKey] = map[string]any{"duck": map[string]any{
			"key": b.tl.Tracks[d.Key].Name, "amount_db": d.Amount, "attack_ms": d.Attack, "release_ms": d.Release,
		}}
		b.warn("track %s: duck kept in metadata.dalcy, not as an OTIO effect", name)
	}
	if t.Blend != "" && p == picture {
		out.Metadata[MetadataKey] = map[string]any{"blend": t.Blend}
		b.warn("track %s: blend %s kept in metadata.dalcy, not as an OTIO effect", name, t.Blend)
	}
	if c := t.Compress; c != nil && p == sound {
		dalcy, _ := out.Metadata[MetadataKey].(map[string]any)
		if dalcy == nil {
			dalcy = map[string]any{}
			out.Metadata[MetadataKey] = dalcy
		}
		dalcy["compress"] = c
		b.warn("track %s: compress kept in metadata.dalcy, not as an OTIO effect", name)
	}
	return out, nil
}

// slice keeps the parts of the spans that the program shows, in program order. A transition stays only when the whole
// blend is inside one run, with frames of the outgoing clip before it; a cut that starts or ends inside a blend, or
// leaves the blend without its outgoing clip, is refused, since the blend could no longer be told in OTIO.
func (b *builder) slice(spans []span) ([]any, error) {
	out := []any{}
	cursor := 0
	for _, sg := range b.segments {
		for _, sp := range spans {
			pos := sg.At + max(sp.start, sg.From) - sg.From
			if tr, ok := sp.item.(*Transition); ok {
				blend := tr.Out.Value
				if sg.From >= sp.start && sg.From < sp.start+blend || sg.To > sp.start && sg.To < sp.start+blend {
					return nil, fmt.Errorf("a range.cut starts or ends inside the blend %q, or removes the clip before it; OTIO cannot show that", tr.Name)
				}
				if sg.From < sp.start && sp.start+blend <= sg.To {
					out = append(out, tr)
					b.sum.Transitions++
				}
				continue
			}
			lo, hi := max(sp.start, sg.From), min(sp.start+sp.frames, sg.To)
			if lo >= hi {
				continue
			}
			if pos > cursor {
				out = append(out, &Gap{Schema: SchemaGap, Metadata: Metadata{}, Source: b.rng(0, pos-cursor), Effects: []any{}, Markers: []any{}})
			}
			switch it := sp.item.(type) {
			case *Clip:
				cp := *it
				cp.Source = b.rng(it.Source.Start.Value+lo-sp.start, hi-lo)
				out = append(out, &cp)
				b.sum.Clips++
			case *Gap:
				cp := *it
				cp.Source = b.rng(0, hi-lo)
				out = append(out, &cp)
			}
			cursor = pos + hi - lo
		}
	}
	return out, nil
}

// transition writes a blend. Every Custom_Transition warns here, so no track kind skips it. The linked sound of a
// video track does not, because the picture's blend of the same clip already did.
func (b *builder) transition(c *project.PlacedClip, linkedSound bool) *Transition {
	tr := &Transition{
		Schema: SchemaTransition, Name: c.Name() + " " + c.Transition, Metadata: Metadata{},
		Type: TypeDissolve, Parameters: map[string]any{}, In: b.time(0), Out: b.time(c.Overlap),
	}
	if c.Transition != "dissolve" {
		tr.Type = TypeCustom
		tr.Metadata[MetadataKey] = map[string]any{"kind": c.Transition}
		if c.TransitionExpr != "" {
			tr.Metadata[MetadataKey].(map[string]any)["expr"] = c.TransitionExpr
		}
		if !linkedSound {
			b.warn("clip %s: %s is written as Custom_Transition with the kind in metadata.dalcy; OTIO has no standard transition of this kind", c.Name(), c.Transition)
		}
	}
	return tr
}

func (b *builder) clip(c *project.PlacedClip, duration int, p part) (*Clip, error) {
	meta, kept := b.clipMetadata(c, p)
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
