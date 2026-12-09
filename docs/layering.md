# Layered effects through timeline edits

Use clip effects for corrections to one shot. Add an ordered top-level `layers` list for effects on the finished
picture. Give each layer a start and an exclusive end. Write a time to pin an end to the program clock, or name a
clip edge to make it follow an edit. A layer without ends covers every video frame. A rectangle selects pixels
on the full-size canvas before draft scaling and encoding.

**Proposal for review.** The three file formats below are alternatives. Only the first is proposed for implementation.
For file syntax, see *Three ways to write the edit*. For editing rules, see *What follows an edit*. For verification,
see *The render check*. The changes to the roadmap are in [the main design](design.md#11-tasks).

## One edit with three intentions

A has a contrast correction. From the first frame of A through the last frame of B, the editor wants a scene
grade, including any cutaway inserted between them. On program frames 12 through 17 a delivery effect lowers
contrast in a 16 × 16 pixel corner, including over a dissolve. The corner must stay at those times.
The scene grade runs first, so the corner receives graded pixels.

All examples use the following common project header. Append one of the six snapshots below to make a project.
The short durations make the frame boundaries visible. Source cuts use the project frame grid.

```yaml
dalcy: 1
output:
  file: out.mp4
  size: 64x48
  fps: 24
  audio_rate: 48000
  video: {codec: h264, crf: 18, preset: medium}
  audio: {codec: aac, bitrate: 192k}
media: {ship: ship.mp4, celia: celia.mp4, thom: thom.mp4, hand: hand.mp4}
```

Make five edits in order. All ranges in the table are timeline frames, start included and end excluded.
“Blend” names the two shots in the dissolve. The three models can produce this same picture.

| Edit | A contrast | Scene gamma | Corner contrast | Blend | End |
|---|---:|---:|---:|---|---:|
| Original cut | [4,16) | [4,24) | [12,18) | A/B [12,16) | 32 |
| Insert X (8 frames) immediately before B | [4,16) | [4,32) | [12,18) | X/B [20,24) | 40 |
| Ripple delete the 4-frame intro | [0,12) | [0,28) | [12,18) | X/B [16,20) | 36 |
| Split B after its sixth source frame | [0,12) | [0,28) | [12,18) | X/B [16,20) | 36 |
| Trim two frames from A’s tail and close the gap | [0,10) | [0,26) | [12,18) | X/B [14,18) | 34 |
| Shorten B’s incoming dissolve from four frames to two | [0,10) | [0,28) | [12,18) | X/B [16,18) | 36 |

## Three ways to write the edit

### 1. Refer to clip edges from a layer

The file stores the reason for the grade to begin and end. Direct edits to clip order, trim and dissolve length
all resolve from the current file. On split, the editing command rewrites the end reference once.
OpenTimelineIO distinguishes a clip’s source range from its range in its parent. A Dalcy edge uses the latter,
after Dalcy’s placement and transition rules. A source marker would answer a different question, such as
“when does this particular recorded frame appear?” [OpenTimelineIO time ranges](https://opentimelineio.readthedocs.io/en/v0.18.1/tutorials/time-ranges.html)

Before the edits:

```yaml
tracks:
  - name: main
    kind: video
    clips:
      - {id: intro, media: ship, in: 0f, out: 4f}
      - {id: a, media: celia, in: 0f, out: 12f, effects: [{color: {contrast: 1.4}}]}
      - {id: b, media: thom, in: 0f, out: 12f, transition: {kind: dissolve, length: 4f}}
      - {id: tail, media: ship, in: 4f, out: 12f}
layers:
  - id: scene
    from: {clip: a, edge: start}
    to: {clip: b, edge: end}
    effects: [{color: {gamma: 1.5}}]
  - id: corner
    from: 12f
    to: 18f
    rect: {x: 0, y: 0, w: 16, h: 16}
    effects: [{color: {contrast: 0.5}}]
```

After the edits:

```yaml
tracks:
  - name: main
    kind: video
    clips:
      - {id: a, media: celia, in: 0f, out: 10f, effects: [{color: {contrast: 1.4}}]}
      - {id: x, media: hand, in: 0f, out: 8f}
      - {id: b, media: thom, in: 0f, out: 6f, transition: {kind: dissolve, length: 2f}}
      - {id: b2, media: thom, in: 6f, out: 12f}
      - {id: tail, media: ship, in: 4f, out: 12f}
layers:
  - id: scene
    from: {clip: a, edge: start}
    to: {clip: b2, edge: end}
    effects: [{color: {gamma: 1.5}}]
  - id: corner
    from: 12f
    to: 18f
    rect: {x: 0, y: 0, w: 16, h: 16}
    effects: [{color: {contrast: 0.5}}]
```

Only the split changes the layer YAML. The new right piece owns B’s former end. An insertion between the
endpoints enters the grade automatically. An unrelated title on a higher video track also receives the grade.

### 2. Put timed adjustment clips on tracks

Each adjustment affects the composite below its track. A later title track can bypass the grade. Premiere
uses adjustment layers this way. Dalcy would also need an edit policy to keep an adjustment in sync with main.
[Premiere adjustment layers](https://helpx.adobe.com/premiere/desktop/add-video-effects/apply-video-effects/create-adjustment-layers.html)

Before the edits:

```yaml
tracks:
  - name: main
    kind: video
    clips:
      - {id: intro, media: ship, in: 0f, out: 4f}
      - {id: a, media: celia, in: 0f, out: 12f, effects: [{color: {contrast: 1.4}}]}
      - {id: b, media: thom, in: 0f, out: 12f, transition: {kind: dissolve, length: 4f}}
      - {id: tail, media: ship, in: 4f, out: 12f}
  - name: grade
    kind: adjustment
    ripple_with: main
    clips:
      - {id: scene, at: 4f, length: 20f, effects: [{color: {gamma: 1.5}}]}
  - name: delivery
    kind: adjustment
    clips:
      - id: corner
        at: 12f
        length: 6f
        rect: {x: 0, y: 0, w: 16, h: 16}
        effects: [{color: {contrast: 0.5}}]
```

After the edits:

```yaml
tracks:
  - name: main
    kind: video
    clips:
      - {id: a, media: celia, in: 0f, out: 10f, effects: [{color: {contrast: 1.4}}]}
      - {id: x, media: hand, in: 0f, out: 8f}
      - {id: b, media: thom, in: 0f, out: 6f, transition: {kind: dissolve, length: 2f}}
      - {id: b2, media: thom, in: 6f, out: 12f}
      - {id: tail, media: ship, in: 4f, out: 12f}
  - name: grade
    kind: adjustment
    ripple_with: main
    clips:
      - {id: scene, at: 0f, length: 28f, effects: [{color: {gamma: 1.5}}]}
  - name: delivery
    kind: adjustment
    clips:
      - id: corner
        at: 12f
        length: 6f
        rect: {x: 0, y: 0, w: 16, h: 16}
        effects: [{color: {contrast: 0.5}}]
```

In this alternative, `ripple_with: main` instructs edit commands to apply main’s insertion/deletion to both
ends of the adjustment. Inserting at its start moves it; inserting at its exclusive end leaves it alone.
An interior insertion extends it. For a deletion, collapse points inside the deleted interval to its start,
then shift later points by the deleted length. Treat a shorter dissolve as inserting time at the end of the
old overlap. A split inserts zero frames. Thus the scene’s stored (start, length) goes (4,20), (4,28),
(0,28), (0,28), (0,26), (0,28). The delivery track omits the link and stays fixed. A’s correction stays on A.

A raw YAML edit has no operation to replay. Moving an adjustment with a clip also needs a rule for moves that
take only part of the adjustment. This model suits a command-driven editor or a project that needs explicit
track heights. It asks a text editor to rewrite the stored adjustment times.

### 3. Make the scene a compound clip

A group plays its children in order in its own time, applies its effects, then plays as one clip in its parent.
The parent’s `sequence_effects` uses program time. Final Cut Pro’s compound clips similarly let an editor
work on a group as one clip. [Final Cut Pro compound clips](https://support.apple.com/guide/final-cut-pro/verca9e8d33/mac)

Before the edits:

```yaml
tracks:
  - name: main
    kind: video
    clips:
      - {id: intro, media: ship, in: 0f, out: 4f}
      - id: scene
        effects: [{color: {gamma: 1.5}}]
        clips:
          - {id: a, media: celia, in: 0f, out: 12f, effects: [{color: {contrast: 1.4}}]}
          - {id: b, media: thom, in: 0f, out: 12f, transition: {kind: dissolve, length: 4f}}
      - {id: tail, media: ship, in: 4f, out: 12f}
sequence_effects:
  - id: corner
    from: 12f
    to: 18f
    rect: {x: 0, y: 0, w: 16, h: 16}
    effects: [{color: {contrast: 0.5}}]
```

After the edits:

```yaml
tracks:
  - name: main
    kind: video
    clips:
      - id: scene
        effects: [{color: {gamma: 1.5}}]
        clips:
          - {id: a, media: celia, in: 0f, out: 10f, effects: [{color: {contrast: 1.4}}]}
          - {id: x, media: hand, in: 0f, out: 8f}
          - {id: b, media: thom, in: 0f, out: 6f, transition: {kind: dissolve, length: 2f}}
          - {id: b2, media: thom, in: 6f, out: 12f}
      - {id: tail, media: ship, in: 4f, out: 12f}
sequence_effects:
  - id: corner
    from: 12f
    to: 18f
    rect: {x: 0, y: 0, w: 16, h: 16}
    effects: [{color: {contrast: 0.5}}]
```

Insert X **inside** the group to give it the grade. Deleting intro moves the group. Splitting B stays inside
the group. Trimming A shortens the group, and shortening the dissolve lengthens it. A keeps its correction;
the outer corner keeps its times. Moving B outside the group removes its grade. Moving the whole group keeps
its contents together. Scopes that cross group boundaries require splitting groups or adding an outer timed
effect. Nesting also adds a second clock to diagnostics and edit commands.

## What follows an edit

For the proposed `layers`, resolve tracks and transitions first. Then resolve endpoints to integer frames on
the program clock. `edge: start` is the first placed frame (the first overlap frame for an incoming dissolve);
`edge: end` is one past the last placed frame. A reference names one clip **instance** by unique ID.
Two uses of the same media can occupy different places. A path such as `tracks[0].clips[2]` is unsuitable as
an anchor because an insertion can change which clip occupies it.

| What the editor means | What to write | Result |
|---|---|---|
| Correct A wherever it goes | A’s existing `effects` | Only A’s contribution changes, including in a blend. |
| Affect the finished picture while A plays | Both edges of A | A title or the other half of a dissolve also changes. |
| Grade everything from A through B | A.start and B.end as above | Insertions, gaps and other tracks inside the span receive the grade. |
| Grade just A and B even if separated | Apply clip effects to A and B | An intervening shot is untouched. The correction runs before dissolves. |
| Reserve a delivery time | Two literal times, in seconds or frames | An edit changes which shot is underneath. |
| Start on a clock cue, finish with B | Literal `from`, clip-edge `to` | Each end follows its own rule. |
| Grade every video frame | Omit both ends | Changing the length of the composed picture changes the layer end. |

An omitted `from` defaults to frame 0. An omitted `to` defaults to `video_end`, the greatest exclusive end of
any placed video clip across all video tracks, including titles and color clips. With no picture, `video_end` is 0.
Assemble the picture on the base canvas over [0, video_end), filling uncovered frames with black. Sound can
continue after that point. A video layer cannot extend the canvas into an audio tail.

Stills, ranges and drafts resolve endpoints against the full project before selecting frames. A still at or
beyond `video_end` reports that the requested frame is outside the picture. A range that crosses `video_end`
can carry the remaining audio, with video frames only through `video_end - 1`. Evaluate layer gates on the
original frame numbers even when a preview starts at a later frame.

| Edit | Proposed behavior |
|---|---|
| Insert / ripple delete / change a transition | Re-run placement, respecting pinned starts; resolve each edge again. A fixed endpoint keeps its number. |
| Trim | The referenced edge follows the new head or tail. A reference cannot pick out an interior source frame. |
| Split | The left piece keeps its ID and incoming transition. The right gets a unique ID. Rewrite every reference to the old end to the right ID; start references still name the left. |
| Move | The ID travels with its clip. The interval covers whatever now lies between its ends. Reversed ends are an edit error. |
| Change speed (later) | Resolve clip duration from the retime before resolving edges. Doubling the speed of a 12-frame hard-cut shot makes its end six frames after its start. Absolute times keep their values. |

The split command copies static clip corrections to both pieces. Existing animated clip effects need an
animation-preserving split (interpolate at the cut, carry the curve on each side). Until that exists for a given
effect, refuse the split with the clip ID and effect path. Likewise refuse a split that would leave the incoming
or outgoing transition longer than its piece. Hand-editing a split requires the same choice of right ID and end
reference; a final YAML file alone cannot distinguish a shortened B from a split whose references were never moved.
A scene anchored to a face, word, or interior source frame would need a future source-time anchor.

## Render order and limits

1. Apply each clip’s effects in file order, in clip time. Blend the corrected clips on their track, then
   composite video tracks bottom to top as in the main design.
2. Apply top-level layers to the completed video in list order; inside each, apply effects in list order.
   Overlap runs both layers, once each. Reordering layers can change the pixels. A rectangle replaces only the
   named pixels on the full-size 4:4:4 canvas with their processed values. Its origin is the upper left.
   Its right and bottom edges are exclusive. A missing rectangle selects the full frame.
3. For a draft with layers, assemble and process the selected frames at `output.size` using the same graph as
   a full render, then downscale the completed frames. This costs full-resolution compositing for those frames.
   Convert to the encoder’s pixel format and encode. Audio follows its existing graph.

Limit the first layer catalog to constant `color.contrast`, `color.gamma` and `color.saturation` (one or more
color entries). Use the same parameter validation and mapping as clip color. These adjustments operate on each
pixel independently. Allow one static integer rectangle. Exclude raw filters, animation, resizing, masks,
feathering and temporal filters from layers until their extent, timing and tests are specified. A hard-edged
rectangle can include a title; a soft window that follows a subject needs a different feature.

Use frame-preserving, opaque planar 4:4:4 for the layer stage. Convert once around the stage, and keep its pixel
format through a rectangle merge so a chroma sample is never shared across its edge. A full-frame adjustment
can gate each filter with the same half-open predicate. For a rectangle, split the current picture, crop and
process one branch, then overlay the patch on the untouched branch with that predicate. Future filters that read
neighboring pixels would need an explicit decision about sampling outside the rectangle.

Pixel isolation applies immediately after the layer on that 4:4:4 canvas. Draft resampling combines pixels.
4:2:0 encoding shares chroma between neighbors. For before/after comparisons, including `still --without` and
frames with every layer bypassed, keep the same pixel-format conversions and scaler in both branches.

The original example’s last three graph statements follow. `[j3]` carries the assembled program at 24 fps
with frame zero at its beginning. In a range compiled from frame R, substitute `n+R` for `n` if the stream
starts at zero. The full render and draft use identical crop and overlay coordinates here.

```text
[j3]eq=gamma=1.5:enable='gte(n,4)*lt(n,24)',split[base][patch];
[patch]crop=16:16:0:0,eq=contrast=0.5[p];
[base][p]overlay=x=0:y=0:format=yuv444:enable='gte(n,12)*lt(n,18)'[out]
```

### Errors and command behavior

Validate both endpoint forms, clip IDs, layer IDs and the allowlist before rendering. Require a unique layer
ID distinct from clip IDs, a nonempty effect list, and `0 <= from < to <= video_end`. Reject references to
an unnamed, missing or audio-only clip, unknown edges, zero or negative rectangle size, and rectangles outside
the output canvas. Report both resolved frames for a reversed or collapsed interval, and the YAML path and line
of the bad field. For an interval beyond the picture, include the requested range and `video_end`.
An unresolved `layers[0].to.clip` names the missing ID in the diagnostic.

A command that removes a referenced clip lists each dependent layer and endpoint. The user can retarget the
endpoint or remove its layer in the same project edit. Validate the resulting file before replacing the old one;
a rejected trim, move, deletion or split leaves the original file intact. Do the same if a shorter picture would
leave a fixed endpoint past the end. Direct file edits use the same validation through `dalcy check`.
`still --without scene` skips just that layer; `--without a` skips A’s clip effects and still renders both layers.

### The render check

On 2026-12-09 a scratch reader consumed the two edge-based YAML snapshots, resolved the cuts and generated the
FFmpeg graphs. On the local FFmpeg n9.1-15 build, real ship, Celia, Thom and hand shots from *Tears of Steel*
rendered at 64 × 48, 24 fps to 8-bit planar YUV 4:4:4. Each comparison used one filter thread and a scope
capped at two CPUs, 2 GiB memory and zero swap, at nice level 10. The raw samples were compared before encoding.

For each snapshot, render four full-frame controls from the same assembled track: no layer, scene only, corner
contrast everywhere, and scene followed by corner contrast everywhere. For each output frame and pixel,
select the control by the hand-calculated table and rectangle, then compare all three planes byte for byte.
The original matched all 294,912 samples in 32 frames. The edited file matched all 331,776 in 36 frames.
The controls produced different pixels. This exercises the graph from decoded inputs through cuts, a dissolve,
ordered full-frame and rectangular color, including the frames just outside each interval.

To repeat with the local shots, decode at 24 fps, trim by source frame, reset PTS, scale to 64 × 48, set SAR to 1
and format to `yuv444p`. Apply A’s `eq=contrast=1.4`. Hard-cut with `concat=n=2:v=1:a=0`; after each join use
`settb=1/24,setpts=N`. The original dissolve uses `xfade=transition=fade:duration=0.166666667:offset=0.500000000`.
In the edited graph these values are `0.083333333` and `0.666666667`; the scene gate becomes [0,28).
Use the three statements above and map the output to raw `yuv444p`. The study’s source files stay outside git.
The product reader, edit commands, multitrack/range parity and audio remain implementation tests in the roadmap.

Two capped FFmpeg checks cover the preview and duration boundaries:

- On a 4 × 4 neutral 4:4:4 frame at luma 96, apply contrast 0.5 to columns 1 and 2, then area-scale to 2 × 2.
  All four luma samples were 104. The draft matched all three planes of the separately downscaled full frame.
- Mux 24 frames at 24 fps with two seconds of mono PCM at 48 kHz. The file contained 24 picture frames and
  96,000 audio samples. A default layer covers [0,24). A layer on [23,24) reaches the last frame;
  `check` must reject [24,48) and [23,25), and `still --at 24f` must report the missing picture.

## Choices for the owner

1. **How should a grade follow an edit?** Use clip edges plus clock times so a hand edit to trim or order needs
   no time updates. A split requires rewriting references to the old end. Adjustment tracks can spare titles
   but need coordinated ripple writes. Compounds move members together but complicate grades across groups.
2. **What can a layer affect initially?** Start with the final picture, scalar color and one hard rectangle.
   Two graph paths cover the worked edit. Titles in the span also change. Interleaved adjustment tracks and
   animated regions would add title control and moving windows at the cost of track selection and animation clocks.
3. **What happens if an edit destroys a span?** Reject the edit and name the broken endpoint so the editor can
   preserve the intended grade. A deletion may require retargeting first. Automatically dropping the layer would
   let the deletion proceed immediately but could remove the grade from surviving shots.
