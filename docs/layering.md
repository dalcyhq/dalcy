# Layered effects through timeline edits

**Revised for agent operation and repeatable delivery.** The owner describes the result and watches it. The agent
submits edits by ID, inspects what they would change, and applies the exact project it previewed. Save the edit
history and render inputs alongside the delivered cut so a later agent can rebuild it from the original materials.

Keep a declarative project with clip effects and ordered picture layers. Store clip edges and clock times
because a fresh agent can recover why a layer follows a shot or stays fixed. Give the agent a resolved
before/after report: a split can leave valid YAML that ends a grade six frames early. YAML stores the current
project. JSON carries operations and results. Footage alone cannot say which edits the owner accepted.
The [replay contract](design.md#recording-and-replaying-a-delivery) defines what else must survive.

**Proposal for review.** The three file formats below are alternatives. Only the first is proposed for implementation.
For the operator contract, see [How an agent makes the edit](#how-an-agent-makes-the-edit).
For the competing file formats, see [Three ways to write the edit](#three-ways-to-write-the-edit).
For measured pixel results, see [The render check](#the-render-check). The roadmap is in [the main design](design.md#11-tasks).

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

Consider the agent’s next session, starting with only the saved project and the owner’s request.

| Representation | What the agent can discover | What can go wrong on this edit |
|---|---|---|
| Clip edges and clock times | The scene ends with B. The corner’s end is a clock cue. | A split can leave a valid reference on the wrong half. The split operation must transfer that reference and report it. |
| Timed adjustment tracks | Track height can spare titles. A ripple command can update numeric ranges. | A saved end at 24f loses the reason it coincided with B. An agent cannot infer where to retarget it after a move. |
| Compound clip | Group membership says exactly which shots to move and grade together. | Inserting X beside the group or inside it can give the same timeline and different pixels. Crossing spans need additional scopes. |

An operation log is also a plausible project format for an agent. It records that B was split, but a new
reader must replay every prior operation with the original semantics just to find the current picture.
Use operations as the input to one edit. Persist their resolved intent in the current project. Revisit
adjustment tracks if the owner needs to exclude higher titles, and groups if the owner needs to move scenes as units.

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

## How an agent makes the edit

### Identify the requested picture

“Grade the whole conversation, including cutaways” means two clip edges. “Correct just these two cameras”
means clip-local corrections. “Keep the cue at frame 12” means a clock time. If the request leaves two visibly
different readings, the agent can show two stills and ask which picture the owner wants. The owner need never
identify a clip ID or choose a file format.

Read `dalcy check --json` first. On success it returns the project revision (SHA-256 of the exact YAML bytes),
fps, video end, clips in track order with source and placed ranges, transitions with both participants and
overlap frames, and layers in execution order with written endpoints, resolved frames, rectangle and effects.
All reported ranges are integer project frames with exclusive ends. Arrays preserve order. Use clip instance
and layer IDs for every write. A path or line number locates a diagnostic only. Generate IDs for new clips in
`init`; an older unnamed clip still plays. For those files, plan a single `assign_ids` operation that fills
missing IDs in file order with the lowest unused `clip-N` (N starts at 1), reports each path/ID pair, and
leaves placement and references intact. Re-read the accepted project before issuing operations on those IDs.

### Plan five edits in one request

Proposed CLI: `dalcy edit plan --base REV --ops edits.json --json`. Supply the revision from `check`.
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
candidate with these proposed commands, substituting the returned plan ID:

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

Task 7 should exercise this path with real commands: start from the original project, feed the plan ID into
still and render, inspect their outputs, apply, reload and compare to the edited project above. Test a valid
split losing its end reference in a deliberately incorrect candidate, a rejected dangling reference, and two
plans from one base. Require the correct split report, a stale-plan rejection and a harmless retry after success.
These are acceptance tests for the proposed interface; the measured renders below exercised the filter graph.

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

A separate scratch reader consumed the documented JSON batch and reached the expected scene bounds after
each of the five edits. Its resulting project matched the edited YAML snapshot and fed the capped renderer.
All 331,776 samples matched again. Changing only the scene end from B2 back to B preserved the 36-frame
duration and changed exactly frames 22–27. This is the visual failure the agent’s split check needs to catch.
The same scratch split placed the two halves of the pinned example at [10,16) and [16,22), with the grade
spanning [10,22). Two independent video-and-audio renders of the five-edit cut also produced identical
container, frame, timing and PCM hashes. The [repeatability check](design.md#recording-and-replaying-a-delivery)
records its settings and file digest.

Two capped FFmpeg checks cover the preview and duration boundaries:

- On a 4 × 4 neutral 4:4:4 frame at luma 96, apply contrast 0.5 to columns 1 and 2, then area-scale to 2 × 2.
  All four luma samples were 104. The draft matched all three planes of the separately downscaled full frame.
- Mux 24 frames at 24 fps with two seconds of mono PCM at 48 kHz. The file contained 24 picture frames and
  96,000 audio samples. A default layer covers [0,24). A layer on [23,24) reaches the last frame;
  `check` must reject [24,48) and [23,25), and `still --at 24f` must report the missing picture.

## Choices for the owner

1. **How should an agent carry the owner’s intent into the next session?** Store clip edges or clock times and
   apply named operations to that state. The next agent can recover the intended anchor from the project alone.
   Implementing plan, inspection and apply costs more than accepting raw YAML writes. A raw write can pass
   validation while shortening a grade on split. Numeric adjustment tracks and compound clips have the tradeoffs above.
2. **What can a layer affect initially?** Start with the final picture, scalar color and one hard rectangle.
   Two graph paths cover the worked edit. Titles in the span also change. Interleaved adjustment tracks and
   animated regions would add title control and moving windows at the cost of track selection and animation clocks.
3. **What happens if an edit destroys a span?** Reject the edit and name the broken endpoint so the editor can
   preserve the intended grade. A deletion may require retargeting first. Automatically dropping the layer would
   let the deletion proceed immediately but could remove the grade from surviving shots.
