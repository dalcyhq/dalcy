# Layered effects through ordered edits

Each layer or cut takes the current timeline as input and produces the timeline for the next layer or cut.
A later cut removes the frames a layer processed, along with their sound. A cut made first changes which
frames the next layer receives. A [`clip.level` op](design.md#ops) acts on the clip before composition.

## The two orders

Start with 40 seconds of one shot at 24 fps. The agent can submit either JSON array to `dalcy edit plan`.
Both operations use the current program clock. The end of every range is exclusive.

**Effect, then cut**

```json
[
  {"op":"layer.add","id":"grade","from":"28s","to":"34s","effects":[{"color":{"saturation":0}}]},
  {"op":"range.cut","from":"30s","to":"32s"}
]
```

**Cut, then effect**

```json
[
  {"op":"range.cut","from":"30s","to":"32s"},
  {"op":"layer.add","id":"grade","from":"28s","to":"34s","effects":[{"color":{"saturation":0}}]}
]
```

| Operation order | Graded frames in the result | Source material graded | At 24 fps |
|---|---|---|---:|
| Effect, then cut | [28s,32s) | [28s,30s) and [32s,34s) | 96 frames |
| Cut, then effect | [28s,34s) | [28s,30s) and [32s,36s) | 144 frames |

Both results last 38 seconds. At output frame 768 (32s), both show source frame 816 (34s). The first shows
it in color and the second in grayscale. This frame distinguishes the two requests without watching either
whole render.

## Saved project and replay

The YAML contains the starting assembly and the ordered program that produces the current timeline. Here is
the effect-first project’s editing data. The existing output encoding settings and managed `replay_head` are
omitted. The cut-first project contains the same two entries in the opposite order.

```yaml
version: 1
output: {fps: 24, size: 64x48, file: out.mp4}
media: {shot: shot.mp4}
tracks:
  - name: main
    kind: video
    clips: [{id: a, media: shot, in: 0s, out: 40s}]
ops:
  - op: layer.add
    id: grade
    from: 28s
    to: 34s
    effects: [{color: {saturation: 0}}]
  - {op: range.cut, from: 30s, to: 32s}
```

An absent `ops` is an empty list. Base tracks, including clip-local effects and base transitions, supply
state zero. After recording starts, edits append instructions. A standalone saved project renders by evaluating
its base and each instruction exactly once. Picture-wide effects are instructions in `ops`.
A derived list of final spans is useful for inspection but cannot
encode which side of a later dissolve a grade processes.

An accepted replay record stores the base revision, the exact ordered suffix submitted in that batch, operation
schema/tool versions, assigned IDs, per-step input/output state digests, and the complete candidate revision
as specified in the [replay contract](design.md#recording-and-replaying-a-delivery). The revision that includes
`replay_head` belongs to the snapshot/manifest outside the hashed edit record. Rebuilding starts at the recorded
baseline, applies each accepted suffix once, checks the step digests, then compares the saved revision.
Loading a snapshot resumes after its last operation. Batch boundaries do not change the picture. Distinct
operation histories remain distinguishable even when their outputs happen to match.
Derive each step digest from the preceding digest, the versioned operation payload and the resulting recipe,
including branch identities and coordinates. Bind cached results to the ordered state and its asset identities.

## How an agent makes the edit

Read `dalcy check --json` for the project revision, fps, current clip instances, track order, source/placed
ranges, transition IDs and contributing arms, live layers, layer order and current video end. Targets use
stable IDs. Paths and lines locate diagnostics. A project with unnamed clips can render; `assign_ids` as a
single-operation batch assigns the lowest unused `clip-N` in file order without changing pixels. New clips and
layers require unique IDs. Reserve allocated IDs throughout the program so a later reference cannot silently
name a different instance.

1. Submit `dalcy edit plan --base REV --ops edits.json --json`. Resolve each selector, time, clip edge,
   range, placement and validation against the result of the immediately preceding operation. A time in an
   operation is local to that step. A clip edge used as a range argument resolves once at that step. An omitted
   layer start or end resolves to zero or the then-current video end. Source trim coordinates identify media
   samples; there is no selector for an earlier program clock.
2. Build each result privately. On the first invalid step return exit 1 with its zero-based index, stable
   error code, target ID/path, current bounds and requested values. For example, cutting [30s,32s) from a
   31s program fails at the cut even if a later operation would lengthen it. A failure publishes no plan.
3. Return the plan ID and base/candidate revisions. For each step report its index, resolved selectors,
   new/removed IDs, predecessor and result intervals, placed clips, layer fragments, transition arms and
   stack order. Include source/effect changes under a layer even when clip IDs and placed bounds match. For a
   dissolved frame, identify each affected arm or the composite. Distinguish scheduled inputs from visible
   pixels. This lets the agent detect a valid effect applied to the wrong material.
4. Inspect the immutable candidate with `still --plan PLAN --at 32s --json`, the same still with
   `--without grade`, and `render --plan PLAN --range 27s-35s --draft --json`. Each invocation verifies the
   candidate digest, keeps its artifacts in a distinct plan directory and resolves media relative to the
   original project. Even an absolute live output path is overridden. Inspect the full render, verify report
   and sheet from one receipt before delivery.
5. Apply with `dalcy edit apply --plan PLAN --json`. Under the project writer lock check project identity,
   candidate digest and live base revision. Install immutable replay records before atomically replacing the
   project. An identical live candidate returns `already_applied`; any other base mismatch returns `stale_base`.
   Deliver the inspected full render by receipt. A failed batch, abandoned preview or stale apply leaves the
   live project intact.

## Evaluation rules

Use immutable stage outputs. A stage carries the current video and audio recipes, placed instances, source
correspondence, gap runs, transition arms and layer nodes. Renderers can use interval slices and a shared
filter graph. They need not render an intermediate file or store a record per frame. Resolve boundaries
to integer project frames before slicing. A frame on the end boundary belongs to the following interval.
For project frame n, use sample boundary round(n × audio_rate / fps), with halfway cases rounded up.
Take differences of those absolute boundaries so adjacent audio slices join without an extra sample.

These are independent example payloads. Track and join selectors must resolve uniquely at their own step.
At a hard join, `left` and `right` name adjacent placed instances.

| Operation | Example fields after `op` |
|---|---|
| `range.insert` | `{"at":"12s","clip":{"id":"x","media":"hand","in":"0s","out":"2s"}}` |
| `range.move` | `{"from":"5s","to":"8s","dest":"12s"}` |
| `range.retime` | `{"from":"5s","to":"8s","speed":{"p":1,"q":2}}` |
| `clip.insert` | `{"track":"main","before":"b","clip":{"id":"x","media":"hand","in":"0s","out":"2s"}}` |
| `clip.remove` / `clip.split` | `{"id":"b"}` / `{"id":"b","at":"16f","right_id":"b2"}` |
| `clip.set` / `clip.move` | `{"id":"b","fields":{"out":"10f"}}` / `{"id":"b","track":"main","before":"a"}` |
| `clip.retime` | `{"id":"b","speed":{"p":2,"q":1}}` |
| `transition.set` | `{"left":"a","right":"b","kind":"dissolve","length":"4f"}` or `{"join":"j","kind":"dissolve","length":"2f"}` |

A simple implementation evaluates `state = apply(state, op)` in array order. A cut references slices of
the preceding state. A layer wraps the selected picture of the preceding state. A later edit consumes those
slices or wrapped pictures. Keep the stage and its input frame coordinate on each reference. Never collect
layers for a final pass over rearranged bare clips. An optimizer must preserve these results across cuts,
repeats, insertions, moves and blends. `check`, plan, apply/reload, still, range, full render and replay all
use this evaluator.

### IDs when an edit divides an instance

Every operation uses the same rule when it splits a placed clip, including implicit splits at an insert,
cut, move source or destination, or retime boundary. Partition the affected input instance at the edit
boundaries. Keep one placed instance per surviving piece, even if two pieces become adjacent again.
Use the *input* timeline order to name pieces before placing them in output order. The earliest surviving
piece keeps the input ID. A whole-instance move or retime keeps its ID. An identity operation creates no
pieces. Skipped or repeated samples inside a retimed piece follow its sampling map and create no new IDs.

Reserve all IDs already used in the project and all fresh IDs supplied by this operation first. Give
each additional surviving piece the lowest unused positive `clip-N`, visiting input tracks in file order,
then instances in placement order (file order breaks ties), then pieces in input-time order. An explicit
`clip.split.right_id` supplies the right piece's reserved ID in place of an allocation. Never reuse a
discarded ID. Layer wrappers keep their layer ID across all these pieces. Filter implementation details,
such as cropping a patch or sampling transition arms, do not split placed instances.

Each step reports the parent ID, input subrange, result ID and output placement for each piece. The next
operation can target any result ID immediately. Record this mapping in the accepted replay step, recompute
it on reload or replay and reject a replay mismatch. Batch boundaries never reset the allocator.

For example, with only `A` on [0s,10s), inserting a two-second clip `X` at 4s gives `A` on [0s,4s),
`X` on [4s,6s) and `clip-1` on [6s,12s). The next instruction
`{"op":"clip.move","id":"clip-1","track":"main","before":"A"}` gives `clip-1, A, X`; only the tail of A moved.

### Edits to the whole program

- **Range cut.** `range.cut {from,to}` ripple-deletes [a,b) on every track, including linked sound, independent
  audio, titles and gaps. Join the current prefix [0,a) to suffix [b,end). Output frame n reads preceding-state
  frame n for n<a and n+(b-a) otherwise. Pins in the suffix move earlier by the cut length. A pin inside the
  cut whose clip has a surviving right part moves to the join. A cut through a transition preserves the original
  blend phase in every surviving frame. It creates a hard join between the two survivors. Apply the same map to
  current clip/layer fragments and reported IDs. Pure audio after the video end remains audio.
- **Insert.** A program insertion at p of length L splits the current program there, inserts the supplied
  material, then shifts the suffix and its pins by L. Inserted footage has its supplied effects. A prior grade
  straddling p becomes two separated fragments. Insertion exactly at either boundary keeps the inserted
  material outside the prior grade. A later layer can cover all three fragments in one operation.
- **Move.** Cut out the current selection, close the gap and insert the extracted, already-processed selection
  at the destination. Resolve the destination in the input stage and translate it once through the removal.
  A destination inside or at either boundary of the moved range is an identity. The layer moves only with
  the selected parts; the remaining fragments can be disjoint. Newly adjacent frames do not acquire a grade.
- **Retime.** Sample the current selection through the retime map and ripple its duration difference through
  the suffix. For positive constant speed p/q in lowest terms and F input frames, use ceil(Fq/p) output frames;
  local output j reads input floor(jp/q). Repeated samples repeat the processed picture, and skipped samples
  disappear. For example, at half speed a two-frame graded selection becomes four graded frames. Linked sound
  follows the same duration and boundaries. A clip's `speed` field applies this map to
  the clip before any op. The `range.retime` and `clip.retime` operations are not supported, and the planner rejects them. A future interpolating mode must define how it combines its input samples.

Program edits use [0,program end), including any audio tail. Picture layers must satisfy
`0 <= from < to <= video_end` at creation; a still requires a picture frame. A later deletion can remove
all coverage from a previously valid layer. Report its empty coverage and keep its ID in the recorded program.
Do not extend coverage to make the layer visible. A whole-picture layer with omitted endpoints covers all
picture frames available at its step; subsequent insertions follow the same rule as explicit ranges.

### Edits to clips, tracks and transitions

A program cut always includes every track. A clip operation names a clip/track and edits only its placement,
linked sound and unpinned followers on that track. Preserve other tracks and pins. For single-track work the
two scopes coincide where their placements agree. Report the selected scope. Resolve any new track overlap
using the declared transition or reject it. Use these rules to carry the *current* pictures through local edits:

- **Split.** Divide the current placed instance at the requested interior boundary. A `source_at` selector
  must identify exactly one such boundary; a timeline `at` selects the current occurrence. The left keeps
  its ID, pin and incoming transition. The right gets a fresh ID and follows the left. Partition source ranges
  and layer fragments without changing any output sample or restarting an animation. B at [10,22), split at
  16f, becomes [10,16) and [16,22). Use the same fragment ID rule as for implicit splits.
- **Trim.** Shortening a head or tail discards its current samples, including their effects. Reposition
  survivors using the clip’s placement. Extending into unused source adds fresh samples with the clip’s
  source-local processing. An earlier time-range layer does not grow into the extension. Trim followed by
  extend differs from undo. Check source bounds, transition length and animation support at each step.
- **Clip insert, remove, move or retime.** Use the corresponding splice, removal, move or resampling map on
  that track. Preserve processed material on surviving or moved pieces. A new instance of the same media is
  fresh material. A non-temporal `clip.set` changes only its named fields. A change to trim, placement, speed
  or transition goes through the corresponding edit rule. No field setter can bypass the evaluator.
- **Transition.** At a hard join, a dissolve of L frames takes the last L pictures of the outgoing operand
  and the first L of the incoming operand *as they exist at that step*. Blend those pairs and shorten the track
  by L. Preserve both operand references and their source coordinates. A grade preceding the dissolve acts on
  its selected operands; a grade following the dissolve acts once on the blended pixels. Gamma correction
  makes the difference visible. Keep the same timing for linked sound.
- **Change a transition.** Replace the selected join using its two surviving arms. For each arm recover the
  current single-arm view through any intervening layers, applying their gates in their own stage clocks.
  Inside the old overlap, viewing an arm alone gives that arm full weight. Outside it, use its ordinary samples.
  Remove the old blend, then construct the new blend from those processed arm views. Both identical parameters
  and setting a hard join to zero are identities. Setting a dissolve to zero restores a hard join of the two
  current arms. The new duration must fit the surviving arms. A range cut never supplies deleted handles.
  If editing leaves discontinuous join fragments, give each surviving fragment an address in the plan report.
  Reject a transition edit on an absent join or ambiguous fragments; the agent can target a reported join.
  A split or trim that would leave an intact requested dissolve longer than either clip is invalid.
  Allocate a stable join ID when creating a transition. Retain it across a resize and record generated
  fragment IDs like split IDs. Derive initial IDs for base dissolves deterministically in track order.

**Multitrack composition.** Retain the recipe for each frame, including its ordered contributors. Reuse
the complete current picture wherever its composition and time mapping are untouched. When a local edit
separates contributors, obtain their views by projecting the preceding recipe onto the retained instances:
drop absent leaves, pass a single surviving blend arm at full weight, preserve alpha for overlays, and keep
each existing layer around its surviving input at its original input time. An empty projection is transparent.
Explicit canvas/gap pictures participate like other inputs. In changed regions, partition the new stack in
track order into maximal consecutive groups sharing an unchanged old subcomposition and time mapping. Render
each group from its preceding recipe, then compose the groups in their new order. Preserve a group that stays
together as one input to its grade. Apply a fresh overlay above a previously graded picture as a fresh
operand. For example, a newly inserted opaque title remains ungraded above that picture. Adding the grade
after the title grades the complete picture. Where previously grouped branches separate and meet again,
their projected effects travel with them; recomposition does not restore a discarded grouping. Track-local
alpha and clip-local effects remain on their respective branches.
In a projected transparent view, apply color to the straight color channels and preserve alpha. Include the
base canvas only in a projection that retains it. Preserve transparent holes in upper contributors.

## Render order and limits

`layer.add` takes a fresh ID, current `from` and `to` selectors, a nonempty ordered `effects` list and an
optional integer `rect: {x,y,w,h}`. Literal times may fall inside any clip, across cuts or inside a dissolve.
Clip-edge selectors use `{clip: ID, edge: start|end}`. File order in the operation array determines when a
layer wraps the current picture; order in its effect list determines the filter order within that wrapper.
Later edits can split or duplicate a wrapper’s coverage across many clips without duplicating the layer ID.
A clip-local correction targets just that clip’s contribution.

`layer.remove` by ID bypasses its surviving wrappers in the current recipe. `layer.set` by ID replaces
parameters or rectangle on those wrappers, keeping their sampled domains. An operation that selects a new
time span uses `layer.add` on the current timeline (remove the old ID first if replacing the look, and use a
fresh ID). A layer reorder by ID exchanges wrappers only within a common effect stack. Reject crossing a
splice, blend or overlay barrier rather than moving an effect to a different input implicitly.
For a bypass preview, `still --without ID` disables those same layer nodes or the named clip’s effects.

Layer filters are constant `color.contrast`, `color.gamma` and `color.saturation`, `curves` and `lut`, each of which may
take a [mask](design.md#masks) (not in a layer with a rectangle). A masked effect is merged in 4:4:4 with the
picture as it was, only on the frames the layer covers. A rectangle selects output
pixels, origin upper left, right/bottom exclusive, on the full-size opaque 4:4:4 canvas. Omit it for the
whole picture. Split, crop, process and overlay the patch at its original position, or gate the full-frame
filter directly. Use the union of the selected fragments **on the appropriate stage input**. An inherited
rectangle keeps its pixel coordinates through a temporal edit. Validate sizes, bounds and filter parameters.
Take audio around a picture-only wrapper unchanged. Compose and process at output size before downscaling
drafts. Stills and ranges resolve the whole program and request the appropriate predecessor frames before
rebasing timestamps. Keep the same conversions and scaler when bypassing a layer. Pixel isolation is measured
on the pre-encode canvas; draft resampling and chroma subsampling can mix neighboring pixels.

## Acceptance tests

Use 40 seconds of frame-identified colored footage at 24 fps for the two JSON arrays above. Feed each array
to plan, render the candidate, apply it, reload the saved YAML, replay from the same baseline and render again.
Compare every decoded source identity and effect boundary with the table. Both results contain 912 frames.
Require 96 versus 144 grayscale frames and different pixels exactly on output [768,816). Repeat with a
rectangle spanning two clips: compare inside and outside independently and verify linked sound loses the same
two seconds. Test the same operations in one batch and in successive batches.

For a capped FFmpeg check, encode the source frame number in luma and use non-neutral chroma. Compile
`layer.add` as `eq=saturation=0:enable='gte(n,672)*lt(n,816)'` on its input stream in both graphs. Compile
the cut as `split`, `trim=end_frame=720` and `trim=start_frame=768`, reset PTS on both parts and concatenate.
Connect these operators in the order read from each array. A test that changes the gate’s end constant between
the two runs would bypass the evaluator under test. Check every luma barcode and both chroma planes before
encoding. Use one filter thread, a two-CPU quota, 2 GiB memory, zero swap and nice level 10.

Additional cases exercise edits where a single saved interval would lose information:

| Sequence | Required check |
|---|---|
| Insert fresh X between two graded frames B and C; move C away | Both B and C retain the grade, X stays fresh, and the gap between B and C stays clear. |
| Insert X into A at 4s, then move only the generated right piece before A | Require the IDs, placement and source ranges in the example above, in one batch, after saving and reloading between steps, and on replay. |
| Grade, split a pinned clip, trim, re-extend from source | Split preserves all pixels and the pin on the left. Trim removes coverage. Added handle frames are fresh. |
| Grade then retime at 1/2 and 2/1 speed | Compare each sampled source frame and grade using the specified floor map. Test duplicate and skipped frames. |
| Grade only an outgoing region then dissolve; swap the operation order | Compare each blended pixel with a reference processing the selected arm or the finished blend, respectively. |
| Resize a dissolve with a subsequent regional grade | Reconstruct both projected arms, apply the new overlap length and compare boundaries and pixels, including a later return to a hard join. |
| Add an upper title before/after a grade; move it across a pinned lower clip | Check original stage order, upper/lower projections, alpha, retained groups, and that no new contribution inherits the grade. |
| Delete every graded frame and insert the same source again | Coverage stays empty until a new layer selects the new instance. |
| Reject an out-of-range intermediate step, then try a valid suffix | Return the failing index, publish no candidate and preserve the live revision. |
| Compare same-recipe draft and full render | Check frame 11/12-style boundaries and a nonzero rectangle origin whose edges fall inside draft pixels. |
| Mux 24 picture frames and 48 frames’ worth of audio | A default layer covers [0,24); reject a new layer in the audio-only tail and a still at frame 24. |

Run paired graphs under the same conversion path. Check layer order with noncommuting filters, compare
with and without one layer, and compare decoded audio separately. The render acceptance tests and delivery
receipts use the [replay comparison](design.md#recording-and-replaying-a-delivery).
