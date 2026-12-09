# Layered effects through timeline edits

A clip effect corrects one shot before transitions. A picture layer processes the composite of all video tracks.
The agent gives each end of a layer either a clip edge that follows the shot or a time fixed to the program
clock. File order determines which effect runs first. A static rectangle limits an effect to part of the picture.

The agent proposes edits by ID, inspects their effect on the picture, and applies the exact candidate it inspected.
YAML stores the project. JSON carries operations, resolved changes and diagnostics. The delivered cut carries the
records needed for [replay](design.md#recording-and-replaying-a-delivery).

See [Layer syntax](#layer-syntax) for the project file, [How an agent makes the edit](#how-an-agent-makes-the-edit)
for the command interface, and [Render acceptance criteria](#render-acceptance-criteria) for frame-level checks.

## One edit with three intentions

A has a contrast correction. From the first frame of A through the last frame of B, the editor wants a scene
grade, including any cutaway inserted between them. On program frames 12 through 17 a delivery effect lowers
contrast in a 16 × 16 pixel corner, including over a dissolve. The corner must stay at those times.
The scene grade runs first, so the corner receives graded pixels.

Append either timeline snapshot below to this common project header.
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
The Blend column names the two shots in the dissolve.

| Edit | A contrast | Scene gamma | Corner contrast | Blend | End |
|---|---:|---:|---:|---|---:|
| Original cut | [4,16) | [4,24) | [12,18) | A/B [12,16) | 32 |
| Insert X (8 frames) immediately before B | [4,16) | [4,32) | [12,18) | X/B [20,24) | 40 |
| Ripple delete the 4-frame intro | [0,12) | [0,28) | [12,18) | X/B [16,20) | 36 |
| Split B after its sixth source frame | [0,12) | [0,28) | [12,18) | X/B [16,20) | 36 |
| Trim two frames from A’s tail and close the gap | [0,10) | [0,26) | [12,18) | X/B [14,18) | 34 |
| Shorten B’s incoming dissolve from four frames to two | [0,10) | [0,28) | [12,18) | X/B [16,18) | 36 |

## Layer syntax

The scene starts at A’s placed start and ends at B’s exclusive end. The corner uses literal frame numbers.
An anchor refers to a clip instance on the timeline. The clip’s source trim remains in source coordinates.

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

## How an agent makes the edit

### Identify the requested picture

For a scene grade that includes cutaways, use two clip edges. For corrections to two individual shots, use
clip-local effects. For a delivery cue at frame 12, use a fixed time. When two readings of a request would
produce different pictures, the agent can show both previews and ask which one the owner wants.

Read `dalcy check --json` first. On success it returns the project revision (SHA-256 of the exact YAML bytes),
fps, video end, clips in track order with source and placed ranges, transitions with both participants and
overlap frames, and layers in execution order with written endpoints, resolved frames, rectangle and effects.
All reported ranges are integer project frames with exclusive ends. Arrays preserve order. Use clip instance
and layer IDs for every write. A path or line number locates a diagnostic only. Generate IDs for new clips in
`init`; an older unnamed clip still plays. For those files, plan a single `assign_ids` operation that fills
missing IDs in file order with the lowest unused `clip-N` (N starts at 1), reports each path/ID pair, and
leaves placement and references intact. Re-read the accepted project before issuing operations on those IDs.

### Plan five edits in one request

Run `dalcy edit plan --base REV --ops edits.json --json` with the revision returned by `check`.
The file below is the whole operation list for the worked example. Each operation sees the result of the
previous one. Insertion names a neighbor on the same track; split takes a source boundary on the project
frame grid and a new, unused ID. A track selector must match exactly one track. Reject unknown operations,
fields, reused IDs and ambiguous destinations. `clip.set` replaces only named editable fields of a clip,
preserving its ID and omitted fields.

```json
[
  {"op":"clip.insert","track":"main","before":"b","clip":{"id":"x","media":"hand","in":"0f","out":"8f"}},
  {"op":"clip.remove","id":"intro"},
  {"op":"clip.split","id":"b","source_at":"6f","right_id":"b2"},
  {"op":"clip.set","id":"a","fields":{"out":"10f"}},
  {"op":"clip.set","id":"b","fields":{"transition":{"kind":"dissolve","length":"2f"}}}
]
```

The command owns placement, reference rewrites and validation. Preserve YAML comments and unaffected list order
when serializing a candidate. Insert and remove ripple through unpinned clips.
Move by instance ID and destination track/neighbor. Reuse `clip.set` for supported clip parameters; reject speed
until retiming is implemented. Use `layer.put` with a complete layer record to create or replace it (append new,
preserve position on replacement), `layer.move` with a neighbor ID to change its order, and `layer.remove` by ID.
For example, deleting B while preserving a grade requires an explicit replacement end in the same batch.
Resolve and validate the final candidate before publishing the plan, so a batch can repair a reference it breaks.
Check operation targets, new IDs and split boundaries at the operation that needs them.

### Inspect the change, including valid surprises

A successful plan returns a plan ID, base and candidate revisions, and a difference between the two resolved
projects. Report added, removed and changed IDs, source cuts, track/list order, written and resolved endpoints,
effect parameters, rectangles, transitions and video end. For each affected layer, report the before/after
intersections of its span with placed video clips, including track and interval. These are scheduled inputs;
an opaque upper track can hide one. Include a layer when those inputs change even if its own YAML and bounds
are identical. Also include an overlapping clip edited in place, even when its ID and placed interval are
identical. Name the changed source range, media binding or clip effects on that input in the layer entry.
A move or order change can affect overlapping objects with unchanged bounds. Preserve both
orders in the report. All diagnostics have stable codes and object IDs where available.

For this batch the agent should see `scene.to` move from B’s end to B2’s end, the scene change from [4,24)
to [0,28), and the dissolve change from A/B [12,16) to X/B [16,18). The corner stays [12,18).
Under the corner, A [12,16) and B [12,18) become X [12,18) and B [16,18). Those changed shots are grounds
for inspection even though the corner passes validation. Compare the report to the requested picture.

For example, this entry in the plan’s `changes.layers` array gives an agent the evidence for inspecting
the fixed cue. The report includes input IDs, track and frame ranges on both sides of the edit:

```json
{"id":"corner",
 "before":{"frames":[12,18],"inputs":[{"track":"main","id":"a","frames":[12,16]},{"track":"main","id":"b","frames":[12,18]}]},
 "after":{"frames":[12,18],"inputs":[{"track":"main","id":"x","frames":[12,18]},{"track":"main","id":"b","frames":[16,18]}]}}
```

A rejected plan produces no applicable plan and exits 1. Example diagnostic from removing B alone in the
original cut (the array index in `op` is zero-based):

```json
{"code":"missing_anchor","layer_id":"scene","path":"layers[0].to.clip","clip_id":"b","op":0}
```

Return all final-state diagnostics with path and YAML line where available. Omit `op` if the failure cannot
be attributed to one operation. On a missing anchor, inspect B’s prior placement and the owner’s scope.
Retarget or remove the layer explicitly, then plan again from the live revision. A reversed span reports both
resolved frames. A stale base reports the current revision and requires reading and replanning.

### View and accept the candidate

The plan saves immutable candidate bytes under `.dalcy/plans/` alongside their digest, the base revision and
project identity. Commands taking `--plan PLAN` verify that digest and resolve media relative to the original
project. Give each preview invocation its own directory under the plan for all outputs, including a draft,
full encode, graph, sheet and verify report. Override the live output destination even when it is absolute.
Return the candidate revision and artifact paths in JSON. Inspect the final
candidate with these commands, substituting the returned plan ID:

```sh
dalcy still --plan PLAN --at 12f --without corner --json
dalcy still --plan PLAN --at 12f --json
dalcy render --plan PLAN --range 11f-19f --draft --json
dalcy render --plan PLAN --json
```

Preserve distinct paths for the two stills. Compare frames 11/12 and 17/18 for the fixed cue, 15/16 for the
incoming dissolve and 27/28 for the grade end. Use the bypassed still to isolate the corner and play the draft
for the transition. Read the full render’s verify JSON and sheet. A valid graph and frame count can accompany
the wrong shot, grade order or region. If the picture is wrong, discard the plan and revise the operations.

`dalcy edit apply --plan PLAN --json` verifies project identity and the candidate digest, then compares the
live project bytes with the plan’s base digest under the same exclusive writer lock used by every Dalcy edit.
Atomically replace the project with the inspected candidate only on a base match. If the live bytes already
match the candidate, return success with `already_applied`; otherwise a base mismatch returns `stale_base`
without a write. Install the accepted replay records before replacing the YAML. The one managed field,
`replay_head`, ties the inspected project to its accepted history. The agent passes the inspected full render’s
receipt ID to `deliver`. The rules for input hashes, record ordering and digest verification are in
[Recording and replaying a delivery](design.md#recording-and-replaying-a-delivery).

The task 7 acceptance test starts from the original project. Pass the plan ID to
still and render, inspect their outputs, apply, reload and compare to the edited project above. Test a valid
split losing its end reference in a deliberately incorrect candidate, a rejected dangling reference, and two
plans from one base. Require the correct split report, a stale-plan rejection and a harmless retry after success.

## What follows an edit

Resolve tracks and transitions before `layers`. Then resolve endpoints to integer frames on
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

| Edit | Placement and references |
|---|---|
| Insert / ripple delete / change a transition | Re-run placement, respecting pinned starts; resolve each edge again. A fixed endpoint keeps its number. |
| Trim | The referenced edge follows the new head or tail. A reference cannot pick out an interior source frame. |
| Split | The left keeps its ID, start pin and incoming transition. The right gets a new ID, omits `at` and `transition`, and follows the left. Transfer old end references to the right. Start references keep the left ID. |
| Move | The ID travels with its clip. The interval covers whatever now lies between its ends. Reversed ends are an edit error. |
| Change speed (later) | Resolve clip duration from the retime before resolving edges. Doubling the speed of a 12-frame hard-cut shot makes its end six frames after its start. Absolute times keep their values. |

For example, B at `10f` with source [0,12) occupies [10,22). After a split at source `6f`, B occupies
[10,16) and the unpinned B2 occupies [16,22). A layer from B.start to B.end now ends at B2.end, still 22f.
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

A command that removes a referenced clip lists each dependent layer and endpoint. The agent can retarget the
endpoint or remove its layer in the same batch. Validate the resulting file before replacing the old one;
a rejected trim, move, deletion or split leaves the original file intact. Do the same if a shorter picture would
leave a fixed endpoint past the end. Direct file edits use the same validation through `dalcy check`.
`still --without scene` skips just that layer; `--without a` skips A’s clip effects and still renders both layers.

### Render acceptance criteria

Use the ship, Celia, Thom and hand shots from *Tears of Steel*, FFmpeg n9.1-15, 64 × 48 pixels at 24 fps and
8-bit planar YUV 4:4:4. Compare raw samples before encoding. Use one filter thread, a two-CPU quota, 2 GiB
of memory, zero swap and nice level 10 for the reference render.

For each snapshot, produce four full-frame controls from the same track: both layers bypassed, scene grade
only, corner contrast applied everywhere, and scene grade followed by corner contrast everywhere. For each
pixel and frame select the control by the expected span and rectangle. Compare all three planes byte for byte.
The two snapshots contain 294,912 samples in 32 frames and 331,776 samples in 36 frames, respectively.

Decode at 24 fps, trim by source frame, reset PTS, scale to 64 × 48, set SAR to 1 and format to `yuv444p`.
Apply `eq=contrast=1.4` to A. Join hard cuts with `concat=n=2:v=1:a=0`, using `settb=1/24,setpts=N` after
each join. For the original cut use `xfade=transition=fade:duration=0.166666667:offset=0.500000000`.
For the edited cut use duration `0.083333333`, offset `0.666666667` and scene frames [0,28).

| Case | Expected result |
|---|---|
| Five JSON edits | Each intermediate span matches the example table. The final timeline matches the edited YAML. |
| End anchor left on B instead of B2 | Duration still equals 36 frames. Frames 22–27 differ from the correct render. |
| Split B at source frame 6 with a start pin of 10f | The pieces occupy [10,16) and [16,22). The grade still spans [10,22). |
| Contrast 0.5 on columns 1 and 2 of a neutral 4 × 4 frame at luma 96 | Area-scaling to 2 × 2 after the layer gives luma 104 at all four pixels. All three planes match a separately downscaled full frame. |
| 24 picture frames and two seconds of mono PCM at 48 kHz | The default layer spans [0,24). Accept [23,24), reject [24,48) and [23,25), and report no picture for `still --at 24f`. |
| Repeat the five-edit delivery | Compare container bytes, decoded frames, PCM and timing using the [replay reference fixture](design.md#recording-and-replaying-a-delivery). |
