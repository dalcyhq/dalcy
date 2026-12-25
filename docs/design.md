# dalcy design

The `probe`, `check`, `render`, `graph`, `still`, `sheet`, `scope`, `sound`, `measure` and `verify` commands work for cuts, transitions, keyframes,
fades, color changes, text and the `range.cut` and `layer.add` ops on several video and audio tracks ([tasks 1 to 6](#11-tasks)).
See [Project file](#3-project-file) for the timeline format,
[Recording and replaying a delivery](#recording-and-replaying-a-delivery) for reproducibility, and
[Tasks](#11-tasks) for implementation milestones.

## Summary

An AI agent operates dalcy. The owner describes the desired cut and watches the result. The agent edits a YAML
timeline, checks the proposed changes, inspects stills and renders, and delivers the selected render with its
replay bundle. The original materials provide the pictures and sound. The bundle identifies the tools and
preserves the edits, generated assets and expected output hashes.

Dalcy is a Go program that compiles the timeline to an FFmpeg command. Its checks cover duration, frame count,
black frames, silence and loudness. A contact sheet lets the agent check which shot or effect appears on screen.
The driving agent makes creative decisions. Speech-to-text runs in a separate whisper.cpp process.

## 1. Timeline and renderer constraints

- Dalcy resolves ripple edits, track order, transitions and keyframes before emitting the filter graph.
  Pass the graph to FFmpeg 9.1 with `-/filter_complex <file>`.
- Snap source cuts and timeline times to the output frame grid. At 25 fps a 0.1 s cut falls between frames.
  Rounding 1,000 such cuts to three frames each gives 120 s of picture.
- Convert to the output rate and trim by frame number, counted from the first source frame, or from a seek frame that
  starts on the output grid (see [Input seeking](#input-seeking)). Seeking by seconds anywhere else can shift the grid
  or shorten the output. For a 25 fps source at 24 fps output, `in: 3.125s` starts at output frame 75. A 12-frame cut
  must select the same source frames as `fps=24,trim=start_frame=75:end_frame=87`.
- Use one input per clip, plus a second input of the same file for the sound of a clip whose picture seeks, and
  measure memory against clip count. Sharing a source with `split` can buffer decoded
  frames until every branch reads them. The distance between source ranges affects the memory requirement.
- Check the picture as well as the FFmpeg exit code. Test mask and blend colors, both blur axes and
  `showspectrumpic` frequency positions with `start` and `stop`. Tracking and AI masks come from external tools.
- The three-cut reference edit uses the ship (0.5–3.5 s), Celia (1–4 s) and Thom (2–5 s) shots. At 1920×1080,
  24 fps, expect 216 frames in nine seconds, with boundaries at frames 72 and 144 and linked sound throughout.

## 2. Who drives it

### An AI agent

The agent works in a loop:

0. Read `dalcy guide`, the instructions of the installed program.
1. Look at the raw footage: `dalcy probe` for size, rate and length, `dalcy sheet` for a grid of stills,
   `dalcy scenes` and `dalcy silence` for cut points, later `dalcy transcribe` for words with times.
2. Create a declarative project from the request. From task 7, change an existing edit through the
   [agent editing interface](layering.md#how-an-agent-makes-the-edit).
3. `dalcy check`: fix every reported problem. Each problem names its place in the file
   (`tracks[0].clips[2].out`) and the line number.
4. `dalcy still --at 12.5s` or `dalcy render --range 10s-15s --draft` to look at one spot cheaply.
5. `dalcy render --report` renders in full, runs the checks and writes `out.verify.json` and `out.sheet.png`: read the
   first and open the second.
6. Revise a candidate that misses the request. From task 7, apply the inspected candidate. Show the owner the render.

With `--json`, success returns one object on stdout. Failure returns one object containing a diagnostics array
on stderr and a nonzero exit code. Media commands return paths to their artifacts. The agent opens PNGs with
its image reader. The owner can compare two previews when a creative choice needs clarification.

### What dalcy does not do in the first version

The initial editor runs without an embedded model, server, GUI or live preview. An embedded agent command
(`dalcy ask`) is an optional roadmap feature.

## 3. Project file

The YAML stores a starting assembly (`tracks`) and editing instructions (`ops`). A missing `ops`
means the base assembly is the result. `clip.level` changes a source picture before the tracks are composed.
`layer.add` and `range.cut` run in order on the resulting picture and sound.
See [the two operation orders](layering.md#the-two-orders).

### Sample

```yaml
version: 1                     # file format version

output:
  file: out.mp4
  size: 1920x1080
  fps: 24
  audio_rate: 48000
  video: {codec: h264, crf: 18, preset: medium}
  audio: {codec: aac, bitrate: 192k}
  loudness: -16                # LUFS; optional, enables two-pass loudnorm on the mix

media:                         # name -> file, relative to this project file
  celia: media/celia.mp4
  thom: media/thom.mp4
  ship: media/ship.mp4
  music: media/local-forecast.mp3

tracks:
  - name: main                 # first video track is the bottom layer
    kind: video
    clips:
      - id: open
        media: ship
        in: 0.5s               # time in the source
        out: 3.5s              # end, not included
        effects:
          - fade_in: {length: 12f}
      - id: celia
        media: celia
        in: 1s
        out: 4s                # no `at`: starts where `open` ends (3s)
        transition: {kind: dissolve, length: 0.5s}
        effects:
          - color: {exposure: 0.2, saturation: 1.1}
      - id: thom
        media: thom
        in: 2s
        out: 5s
        volume: -3dB           # this clip's own sound

  - name: titles               # later video tracks sit on top
    kind: video
    clips:
      - id: title
        text: "TEARS OF STEEL"
        at: 0.5s               # upper-track clips usually pin their start
        length: 2.5s
        style: {font: "DejaVu Sans:bold", size: 96, color: white}
        effects:
          - transform:         # x, y: pixels moved from the clip's resting place
              y: [{at: 0s, value: 120}, {at: 1s, value: 0, ease: out}]
          - opacity: [{at: 0s, value: 0}, {at: 0.5s, value: 1}, {at: 2s, value: 1}, {at: 2.5s, value: 0}]

  - name: music
    kind: audio
    clips:
      - media: music
        in: 10s
        out: 18.5s
        volume:
          - {at: 0s, value: -12dB}
          - {at: 7s, value: -12dB}
          - {at: 8.5s, value: -60dB}
```

### Rules

- **Times.** A time is written `2.5s` (seconds) or `60f` (frames at `output.fps`). A bare number is an error,
  because it could mean either. dalcy turns every time into a whole frame number at `output.fps`. A time that
  falls between frames is rounded to the nearest frame, and `dalcy check` warns about it.
- **Source times.** `in` and `out` are times in the source file, after converting the source to `output.fps`.
  `out` is not included, so the clip lasts `out - in`. A text or color clip has `length` instead.
- **Placement.** A clip with `at` starts at that timeline time. A clip without `at` starts where the previous clip
  on the same track ends. Deleting a clip without `at` therefore moves every later unpinned clip on that track
  earlier, the same as a ripple delete. Two clips on one track that overlap are an error.
- **Stacking.** Video tracks are layered in file order: the first is the bottom. Gaps in the first video track are
  black. Gaps in later video tracks are transparent. Audio tracks, and the sound of video clips, are mixed at
  their own levels without dividing by the number of tracks.
- **Linked sound.** A video clip whose media has sound plays that sound unless it says `audio: false`. `volume`
  on a video clip sets that sound's level.
- **Speed.** `speed` on a media clip plays its `in`-`out` range faster (above 1) or slower (below 1). It is a
  decimal from 0.1 to 16 with at most three places, so that it is an exact fraction p/q. Output frame j of the clip
  shows source frame floor(j × p/q) of the range, so slow motion repeats frames and fast motion skips them; nothing is
  blended. The clip lasts the fewest frames that reach the end of the range, ceil(F × q/p) for F source frames, and
  placement, transitions, effects and keyframes use that length. Linked sound plays at the same speed, and its pitch
  follows the speed. A clip's speed is part of the program before any op, so a `layer.add` and a `range.cut` count the retimed
  frames and each frame keeps its source identity. An image, color or text clip takes no `speed`.
- **Speed ramps.** `speed` may also be a list of keys `{at, value, ease}`, with `at` in output time from the clip's
  start and `ease` `linear` (default) or `hold`. The speed goes in a straight line from one key's value to the next, or
  stays at the earlier value until the next key for `hold`; before the first key and after the last it is that key's
  value. Output frame j shows the last source frame that has started by j, which is source frame floor(P(j)) where P is
  the integral of the speed over the output frames. The clip lasts until the frame after the range would start. A key
  past the clip's end still counts: the line toward it sets the speed over the part of the clip that plays, so a clip
  that ends before the last key does not reach that key's speed. A key list with one key is a constant speed.
- **Smooth slow motion.** `smooth: true` on a media clip shows its frames with interpolated ones in between instead
  of repeats. It needs a constant `speed` from 0.25 up to, not including, 1, with at most 2 decimal places (so the
  numerator of the speed's fraction is at most 99), a clip of an 8-bit planar video file on a video track, and no
  `seek`; the clip lasts at most 1800 output frames, and its picture, fitted to the output size, is at least 32
  pixels on each side (the interpolator's limit). One table, `project.SmoothRules`, holds these rules; the check and
  the render both run it, and the guide lists it. The fitted size is measured by running the render's own scale on
  the file's first frame, so a pixel aspect ratio or a rotation counts as it renders.
  The check also decodes every frame of the file, which has at most 3600 frames, and refuses a clip when any member of
  `ffmpeg.PictureMembers` (size, pixel format, color matrix, color range, chroma location, and as precautions that no
  run measured: primaries, transfer, pixel aspect ratio, field order, rotation) changes before 2 frames past the clip's
  end. The list starts from what FFmpeg's input-change check reads (`send_frame` in fftools/ffmpeg_filter.c). A change of
  size, pixel format, color matrix, color range or chroma location was run: FFmpeg rebuilt its filters and counted frames
  again, so the clip would get the wrong frames. Output frame j
  shows the source at j*P/Q (the speed is P/Q), made by `minterpolate` from the two source frames around it. The
  source frames are put on the stretched time line before the scale and interpolated after it, at the output size.
  A piece that starts inside the clip starts the interpolator at the first source frame, at or before the one it needs
  less one, whose number is a multiple of P, so the output grid sits on the same frames as in the whole clip and the
  frames match. A source frame that falls on an output frame comes out unchanged. The interpolator's scene detection is on
  (`scd=fdiff`, threshold 10): between two source frames that differ by a cut, the frames made repeat the first. A grade that checks a frame (`blur`,
  `sharpen`, `balance`, `vignette`, a key) measures the source frame the clip shows at that time, not the made frame.
  Stabilize and video_denoise refuse a retimed clip, so they refuse a smooth one.
- **Transitions.** `transition` on a clip blends it with the previous clip on the same track over `length`. The
  clip starts `length` earlier, so the track gets `length` shorter; later unpinned clips move earlier too. This is
  what ffmpeg's `xfade` and `acrossfade` do. `kind` is `dissolve` (a crossfade), `scatter` (xfade's own `dissolve`,
  which swaps scattered pixels), or the name of another `xfade` transition: wipes, slides, covers, reveals, diagonals, slices, winds, crops,
  fades to black, white or gray, and more. `dalcy guide` lists them from the code table. A kind has no settings, except `custom`. `circlecrop` and `rectcrop`
  paint opaque black outside the picture, so a video track above the first refuses them; an audio track takes any kind. `fadeblack` and
  `fadewhite` paint their colour over a transparent base there, and are allowed.
  `custom` is a formula in `expr`, which xfade's `custom` transition evaluates per pixel and plane. One parser in
  `internal/project` reads it for the check and for the compiler: it accepts numbers, eight variables, a fixed list of
  functions, `+ - *` and `/` by `W`, `H` or a number of at least 1, within a length, depth and node limit, so no formula
  can divide by zero or give a value that is not a number. The compiler writes the parsed text inside `clip(...,0,255)`,
  because xfade wraps a result outside the 8-bit range. A video track above the first refuses `custom`, since there the
  planes are premultiplied colour and alpha and a formula acts on each alone.
  The sound of every kind crosses over the same length, as for a dissolve. A clip with a transition takes no `at`, neither clip may
  be shorter than `length`, `length` is at most 60 s, and the two transitions of one clip may not overlap.
- **Keyframes.** Any parameter marked "animatable" in the effect catalog takes either a value or a list of
  `{at, value, ease}`. `at` is time from the clip's start, so moving a clip moves its animation. `ease` is
  `linear` (default), `in`, `out`, `in_out` or `hold`, and shapes the move into that key from the one before. Before the first
  key the value is the first key's value; after the last key it is the last key's value.
- **Fitting.** A source whose size differs from `output.size` is scaled to fit inside it and centred, with black
  bars on the first track and transparent bars on later tracks. `fit: cover` fills the frame and crops instead;
  `fit: stretch` ignores the aspect ratio.
- **IDs.** An existing clip without an ID can render. New clips created by commands have unique IDs. Mutations
  and clip-edge selectors target IDs. A diagnostic can locate an unnamed clip by its path. The
  [agent editing interface](layering.md#how-an-agent-makes-the-edit) defines how an agent assigns missing IDs.
- **Strictness.** An unknown field is an error, so a misspelled `ease: inout` or `trnasition:` stops `check`
  instead of being ignored.

### Clip kinds

| Kind | Fields | ffmpeg source |
|---|---|---|
| Media clip | `media`, `in`, `out`, `seek` | the file, one input per clip |
| Image clip | `media` (PNG/JPEG), `length` | the file with `-loop 1` |
| Text clip | `text`, `length`, `style` | `drawtext` on a `color` source: black on the first track, clear above |
| Color clip | `color: "#202020"`, `length` | `color` source |
| Silence / gap | omit the clip and pin the next one with `at` | `color` black or transparent, `anullsrc` |

A text clip draws its `text` in the middle of the picture, with each line centred, exactly as written. `transform`
moves it from there. `style` takes `font` (a fontconfig name such as `DejaVu Sans:bold`, or a `.ttf`, `.otf` or
`.ttc` file), `size` in output pixels (a twelfth of the picture height if unset) and `color` (`#RRGGBB`, `white` or
`black`). Fontconfig replaces a name it does not know with another font without an error, so `check` cannot catch a
misspelled name; a font file is checked.

`style` also takes an outline, a shadow, a box and a placement. All are optional, and a title that sets none of them is
drawn exactly as before.

```yaml
style:
  outline: {width: 4, color: black}          # pixels, 1 to 50; the color defaults to black
  shadow: {x: 3, y: 3, color: "#000000A0"}   # offset in pixels, -50 to 50, not both 0
  box: {color: "#000000A0", padding: 16}     # padding in pixels, 0 to 200, 12 if unset
  position: bottom-left                      # top, middle or bottom; then left, center or right
  margin: 48                                 # pixels from the edge, 0 to 1000
```

A lower third puts a bar behind the letters, as an alternative to `box`:

```yaml
style:
  size: 48
  position: bottom-left
  margin: 60
  bar: {color: "#101080C0", height: 150, width: 900, padding: 32}
```

Their colors take `#RRGGBB`, `#RRGGBBAA` (alpha last), `white` or `black`. The shadow is a hard copy of the letters
without blur, and the box is one rectangle around all lines, with square corners. `margin` is the gap between the
picture edge and the outermost thing drawn on that edge, so the compiler adds the outline, the box padding and the
shadow offset towards the edge. `position` also aligns the lines of a multi-line title to the left, center or right.
A grade colors the outline, shadow and box with the letters. `check` warns when the margin and decoration take more
than a third of the picture's short side.

`bar` is a rectangle of a set size for a lower third, drawn behind the letters with `drawbox` in the title's own
filter chain. `height` is required. `width` is the picture width if unset, and then the bar spans the picture and
`margin` applies only above or below it. `position` and `margin` place the bar, and the letters are centred between
its top and bottom and aligned to the same horizontal word, `padding` pixels from the bar's edge (a `center` title
ignores `padding`). The bar does not grow with the text. A title takes a `bar` or a `box`, not both, and a bar needs
text. `check` warns when the bar does not fit the picture and when it is shorter than the lines of letters.
The bar is part of the title layer, so `transform`, fades, `opacity` and a grade act on it with the letters.
`verify` has no check for the bar: it cannot tell the bar from the picture under it on every correct render.

### Ops

`ops` lists edits. Cuts and layers apply to the picture and sound the previous cut or layer left, so their times
are the program's at that step. See [layered effects](layering.md) for the evaluation rules.

```yaml
ops:
  - {op: layer.add, id: grade, from: 28s, to: 34s, effects: [{color: {saturation: 0}}]}
  - {op: range.cut, from: 30s, to: 32s}
  - {op: clip.level, id: interview, rotate: -2.5}
```

| Op | Fields | What it does |
|---|---|---|
| `range.cut` | `from`, `to` | Removes the range from every track and closes the gap. Blends and keyframes keep the values each surviving frame had. It may not remove all the picture. |
| `layer.add` | `id`, `effects`, and optionally `from`, `to`, `rect` | Changes the picture of the range (all of it by default) with constant `color` `contrast`, `gamma` and `saturation`, `curves` or `lut`, inside `rect: {x, y, w, h}` if given, or under the effect's own [`mask`](#masks); a layer with a `rect` takes no mask. Sound is untouched. |
| `clip.level` | `id` of a video clip, `rotate` in clockwise degrees from −45 to 45 | Rotates the source before composition, crops a centered rectangle to the output aspect ratio, and scales it to the output size. One angle applies to the whole clip. |

`dalcy level --clip ID` estimates roll from vertical lines in sampled source frames. With `--water-horizon`,
it looks for one long boundary between brighter and darker regions. It reports an angle and confidence, and
plans one `clip.level` op for consistent roll from half a degree through eight degrees. The correction has
the opposite sign from the estimated roll. The crop rounds both dimensions inward to even pixels and leaves
an allowance for interpolation at the source edges. `check` warns when resizing needs to upscale the crop.
The op takes square-pixel video and refuses a clip with stabilization, video denoise, smooth slow motion,
a mask or a key.

`check` reads the ops in order and stops at the first wrong one. `check --json` gives the project's `revision`, the
SHA-256 of its bytes, and the ops as `steps`.

`edit plan --base REVISION --ops FILE.json` adds the JSON array of ops to the end of `ops` and checks the result. With
`--replace`, a `layer.add` with the `id` of a layer in the project takes that layer's place in the list, and the other
ops go to the end. A plan that would replace no layer is refused, and so is one that replaces a layer twice. With
`--before-cuts`, new layers go before the first `range.cut`, or to the end when there is none, so their times are those
of the program before any cut and the cuts take the same frames from a layer's matte as from the picture. It takes only
`layer.add`, and a replaced layer keeps its place. The project is written as it was, except that `ops` is written out
again; its top level must be a block mapping, and a project written as one `{...}` is refused. The plan lives in
`.dalcy/plans/<ID>/` and its ID follows from the base and candidate bytes. The report gives both revisions and, for each
new step, its frames and the picture length before and after it. A wrong step fails with its index and leaves no plan.
With `--candidate FILE` in place of `--ops`, the plan is the project as FILE has it, so it can hold any change, such as a
new text track. FILE is an edited copy of the whole project file and may be in any folder; its media are found beside the
project. The report has no steps. A copy that is the same as the project, or that `check` refuses, leaves no plan.
`--plan ID` makes `check`, `graph`, `render`, `still`, `sheet` and `scope` read the candidate, with media found beside
the project and everything written inside the plan's directory. `edit apply --plan ID` replaces the project, under a
lock file, only while its revision is still the plan's base. It reports `applied`, `already_applied` when the project is
already the candidate, or fails with `stale_base`. `render`, `still`, `sheet`, `graph` and `verify` work on the program
after the ops.

### Starter project

`dalcy init [dir] [file...]` writes `dir/edit.dalcy.yaml` (default `.`) for the media in `dir`. It probes every
regular file there that does not start with a dot or end in `.yaml`, in name order, leaving out the output file of the project that
`--force` replaces, and skips what is not media. When
files are named, it uses only those, relative to `dir`, in the order given, and a named file that is not media is an
error. Each media file is listed under `media` with a name made from its file name (other characters become `_`, and
a repeat gets `_2`, `_3`). Each video file becomes one clip that plays the whole file on the track `main`, and each
audio-only file one on the track `audio`; images are listed and not placed. `output.size` and `output.fps` come from
the first video file, with the picture as it is shown: a file stored with a quarter-turn rotation, as phones store
portrait video, gives its height by its width (`--size WxH` overrides the size). The output file is the name after `-o`, else the
replaced project's, else the first of `out.mp4`, `out-2.mp4` that does not exist in `dir`. Every path is written as a YAML scalar, so names with `#` or `: ` read back unchanged. A folder with no
video file is refused with exit 1 and a message saying so, because a project needs a picture.

Clips are named `clip-1`, `clip-2` and so on, in clip order, video first. These are the IDs that `clip.split` and
the other ops of [layering.md](layering.md#ids-when-an-edit-divides-an-instance) extend with the lowest unused
`clip-N`, so a plan written against the starter names its clips before it applies. The starter is loaded as a project
before it is written, so one that does not load is never saved. `init` stops with exit 1 when the project file exists,
unless `--force` replaces it, which numbers the clips again. The project is checked from a file of its own and
then linked into place, so two `init` commands at once publish one project and the other stops. The report (`--json`) lists each clip's ID, media name
and frames, and the frames of the program.

## 4. Commands

| Command | Job | Output | Task |
|---|---|---|---|
| `dalcy probe <file>...` | Size as shown, display rotation, frame rate, length, sound channels of each file (`ffprobe`) | text / JSON | 1 |
| `dalcy check` | Load and validate the project, print every problem with path and line; `--dir DIR` names the folder the project belongs to when `-p` names a file kept elsewhere: the files the project names and `.dalcy/` are then in DIR, and it does not go with `--plan` | text / JSON, exit 1 on errors | 1 |
| `dalcy render` | Compile, run ffmpeg, save the graph; from task 3 also run `verify`; with `--report` also save the command and write a sheet; `-o FILE` writes FILE (relative to the project, inside its folder, checked as `output.file` is) in place of `output.file`, and does not go with `--range` or `--draft` | `out.mp4`; with `--report` also `out.verify.json`, `out.sheet.png` and `.dalcy/render.sh` | 1; checks in 3 |
| `dalcy graph` | Print the ffmpeg command, the filter graph and the seek note of each clip without running it | text | 2 |
| `dalcy graph --draft-ranges A-B,...` | Print a key for the draft render of each range without running it. `render --range` and `--draft` report the key of the file they write. The key is the SHA-256 of the FFmpeg version, its arguments, the filter graph and the size, modification time, change time and inode of every file the draft reads. Systems other than Linux and macOS do not give the last two, so the key is empty there. A project with `output.copy` is refused, as `render --draft` refuses it | text / JSON | - |
| `dalcy render --range A-B --draft` | Render only part of the timeline, at 480p with a fast preset. The JSON of a preview, and of `still`, lists in `inputs` the absolute path of the project file (a plan's candidate with `--plan`) and of every file the preview is made from; clip media it does not show are left out | file | 2 |
| `dalcy render --chunks N --jobs J` | Render the picture in N parts and join them | `out.mp4` and checks as for a full render | 16 |
| `dalcy still --at T` | One frame; `--without <id>` bypasses a clip’s effects or a single layer | PNG | 2; layers in 7 |
| `dalcy sheet` | Grid of stills of the timeline or a file, each labelled with its time | PNG | 2 |
| `dalcy sound --range A-B [<file>]` | Waveform and spectrum pictures of a span of the timeline mix or of a file, and the peak and RMS of each channel in dBFS; for looking, not a check | 2 PNGs, text / JSON | - |
| `dalcy measure <file>` | Loudness, true peak, silence, black frames, cuts, brightness per second | JSON | 3 |
| `dalcy verify <file>` | Compare a render with the timeline: pass or fail per check | JSON, exit 3 on failure | 3 |
| `dalcy scenes <file>` | Cut points in raw footage (`scdet`) | JSON | 8 |
| `dalcy silence <file>` | Silent ranges in raw footage (`silencedetect`) | JSON | 8 |
| `dalcy transcribe <file>` | Words with start and end times (whisper.cpp) | JSON | 8 |
| `dalcy detect <file>` | Sampled object detections and suggested empty ranges (local OpenVINO model) | JSON | 25 |
| `dalcy captions` | SRT from the transcripts of the clips on the timeline | SRT | 8 |
| `dalcy captions import <file>` | Check an `.srt` or `.vtt` file and write it as the project's SRT | text / JSON, exit 1 on a refused cue | 8 |
| `dalcy edit plan --base REV --ops FILE [--replace] [--before-cuts]` | Build an isolated candidate and report its steps | plan ID, revisions, resolved steps | 7 |
| `dalcy edit plan --base REV --candidate FILE` | Build an isolated candidate from an edited copy of the project file | plan ID, revisions | 7 |
| `dalcy edit apply --plan PLAN` | Replace the matching base with the inspected candidate | revision and application status | 7 |
| `dalcy deliver --render RECEIPT --out DIR` | Publish the selected full render and its replay bundle together | delivery paths and digests | 7 |
| `dalcy replay BUNDLE --media-dir DIR --out DIR --json` | Rebuild a delivered cut in a fresh directory and compare it with the recorded result | stage and hash comparisons | 7 |
| `dalcy init [dir]` | Write a starter `edit.dalcy.yaml` listing the media files found in `dir` | file | 9 |
| `dalcy export otio` | Write the program as an OpenTimelineIO file | `.otio` JSON | 18 |
| `dalcy guide [--list] [topic...]` | Print the agent instructions of this binary: `workflow`, `project`, `checks`, `commands` | text | 23 |

The project file is `edit.dalcy.yaml` in the current directory unless `-p <file>` says otherwise. Exit codes:
0 success, 1 project problems, 2 ffmpeg failed, 3 a verify check failed. When ffmpeg fails, dalcy prints its last
20 lines of stderr and the path of the full log.

dalcy writes its working files next to the project in `.dalcy/`: the last full render's graph and command
(`graph.txt`, and `render.sh` with `--report`), ffmpeg logs, and later transcripts. Stills, sheets and renders with `--range` or
`--draft` go to `.dalcy/preview/`, so a preview never replaces the output file or its graph and command. From task 7, this directory also holds unaccepted
plans and their previews. Deleting a plan discards its ID. The agent can generate a new plan from the
operation list and current project.

### Export to OpenTimelineIO

`dalcy export otio [-o FILE] [--force] [--plan ID] [--json]` writes the tracks as an OpenTimelineIO (OTIO) JSON file,
by default `<project name>.otio` beside the project (`-o` is relative to the project), so an NLE can open the edit.
It reads the placed timeline, so it needs no render and runs no ffmpeg beyond the media probe. It never replaces a file
unless `--force` is given, and even then only a file that an earlier export wrote (a Timeline whose
`metadata.dalcy.exporter` is `otio`); any other existing file is left as it is. The file is written whole or not at all. With `--plan` it exports the plan's candidate
to `<project name>.otio` in the plan's own directory, and `-o` is refused. It does not import. Every time is
a `RationalTime.1` of whole frames at `output.fps`.

| Dalcy | OTIO |
|---|---|
| project | `Timeline.1`, whose `tracks` is a `Stack.1`; `metadata.dalcy` holds the project revision and size |
| video or audio track | `Track.1` with `kind` `Video` or `Audio`, children in timeline order |
| media or image clip | `Clip.1` named by the clip id, `source_range` from `in` for the clip's length, `ExternalReference.1` with an absolute `file://` URL |
| color or text clip | `Clip.1` with a `MissingReference.1`; the text, font, size and color are in `metadata.dalcy` |
| linked sound of a video track's clips | a `Track.1` of kind `Audio` named `<track> sound`, with the same clip, gap and transition layout over the clips that play sound |
| empty time between clips | `Gap.1` |
| `dissolve` | `Transition.1` of type `SMPTE_Dissolve` |
| any other kind | `Transition.1` of type `Custom_Transition`, the kind in `metadata.dalcy.kind`, and for `custom` the formula in `metadata.dalcy.expr` |
| markers | none; dalcy has none |

dalcy starts the clip after a transition early, so that both play during the overlap of `L` frames, while OTIO items
keep their own lengths. The export therefore ends the outgoing clip where the incoming clip starts and puts the
transition between them with `in_offset` 0 and `out_offset` `L`. The outgoing clip's remaining `L` source frames are
its handle. Every item then sits where dalcy places it, and the track keeps its length.

OTIO has no field for color, curves, lookup tables and masks, `transform`, `opacity`, fades, keyframes, `volume`,
`audio_eq`, `hum`, `denoise`, `compress`, `stabilize`, `video_denoise`, `chroma_key` and `luma_key`. The export writes them under `metadata.dalcy` on the clip and prints one warning
for each clip that has some, and for each transition that is not a dissolve, to stderr; `--json` lists them as `warnings`. It adds no OTIO effect. The settings are written as parsed,
with every field, so two different masks never give the same metadata. A track's `duck` and `blend` are kept in the track's
metadata and warned about the same way.

The tracks are the program after the ops. Each `range.cut` removes its frames from every track, so clips are cut where
the cut falls, and the file holds no trace of the cut but its record in `metadata.dalcy.ops`. That list also holds each
`layer.add` with its effects, frames (those of the program at that step, before later cuts), `rect`, and a warning.

The export stops with exit 1 and writes nothing for a project with `check` errors, a clip whose `speed` changes
its length, a clip that a transition wholly covers, a blend between a clip with sound and one without, or a `range.cut` that starts or ends inside a transition or leaves
it without its outgoing clip. Exporting a speed change is follow-up work.

### Recording and replaying a delivery

Make two things portable: the exact accepted project and a recipe for rebuilding it from the first saved
project. Each successful full render returns an immutable receipt ID with its plan, project revision, input
hashes, output SHA-256 and inspection artifact paths. The agent keeps the receipt for the render it inspected.
`dalcy deliver --render RECEIPT --out DIR --json` requires that receipt’s candidate to be applied and its
input hashes to match. Copy that receipt’s output into staging and hash the staged file. Publish the directory
only if the digest matches and the bundle includes that receipt and all required records and assets.

| Save in the versioned bundle | What replay uses |
|---|---|
| Starting project bytes and accepted project bytes at each revision | Reconstruct the exact baseline, compare each replayed edit, or render the final snapshot directly. A project imported halfway through a job starts a new recorded history. |
| Ordered JSON suffixes, schema versions, assigned IDs, parent records and per-step digests | Replay from the saved baseline. Apply each suffix exactly once in its original order and verify the resulting snapshot. |
| Brief, clarifications, chosen edits and observable run trace | Record command arguments, input and result references, diagnostics, preview selections, rejections and approvals. |
| Asset inventory with logical ID, role, size and SHA-256 of actual bytes | Bind originals by content after relocation. Include all streams and sidecars used. A pathname, mtime or media title can only help locate a candidate file. |
| Generated or external dependencies | Archive actual timed transcripts, captions, model/tool inputs and outputs, masks, tracks, LUTs, images and generated audio. Record model/weights identity, settings and seeds where available. |
| Resolved font files and face indices, including fallbacks, plus text and shaping settings | Bind each font to the recorded bytes on replay. A family name can resolve to different glyphs on another machine. |
| Dalcy, FFmpeg, ffprobe and auxiliary tool versions, binaries, libraries and build hashes | Locate the exact tools in a retained runtime or image verified by digest. |
| Platform and execution settings | Record codec, device/driver, threads, pixel/sample formats, scaler, time bases, seeds and relevant environment. |
| Exact graph and argument vector, encoder/mux settings, verification results and expected media hashes | Compare compilation, frame timing, decoded picture, decoded sound and final container separately. |

Persist accepted records in a project-side `replay/` store, outside disposable `.dalcy/`. Name immutable
objects by SHA-256. Keep originals separately if their exact bytes are available; bundle small dependencies
and generated outputs directly. Keep a retrievable copy of the pinned runtime and any external dependencies
with the project archive. A recorded hash can identify a missing tool, font or asset, but cannot restore it.
Record render-time input hashes from the files actually used. A plan uses those same asset identities throughout
inspection and delivery. Recheck or render from immutable copies if the source files can change during a run.
A raw filter or external command with unknown file, clock, randomness or network dependencies may still
render. Mark its run as incomplete for exact replay unless those dependencies can be bound and verified.
Report the specific step and unresolved dependency to the agent.

Give an accepted project one managed field, `replay_head`, linking to its edit record. A legacy project without
the field supplies its exact bytes as the initial checkpoint. Compute the edit-record ID from the parent,
base revision, operation payload, format/tool identity and candidate YAML serialized with `replay_head` omitted.
Insert that ID, then compute the revision of the complete candidate for planning and inspection. This order
avoids hashing a record that contains its own hash. Store complete accepted snapshots by their separate
revision hashes. An edit plan prepares its records privately. Under the apply lock, durably install the
immutable records, snapshots and parent chain before atomically replacing the project. A crash can leave an
unreferenced record; a retry follows the head in the live project. Render and trace receipts refer to that
head and are sealed into the delivery manifest after rendering. They do not alter the inspected candidate.
Append observable attempts and their outputs to a durable run trace as they happen, including failed plans.
Start recording when the agent receives the brief. The agent supplies owner requests, external tool calls,
model identities/settings and the returned decisions or artifacts. Dalcy cannot capture an exchange it never
sees. Mark omitted or unavailable steps in the bundle and report the boundary of the reproducible history.
Rejected candidates belong to that trace and never advance the accepted head. A manually modified live file
whose revision disagrees with its recorded snapshot must be explicitly imported as a new checkpoint.

Replay into an empty output directory. Verify the bundle’s object hashes, bind originals by hash and report
missing or changed dependencies before rendering. Preserve the logical project paths when resolving relocated
media. Restore the baseline and replay batches with the recorded implementation. Check the project revision
at each step. Keep the exact executed graph and argument vector in the receipt. Also save their portable
forms: before FFmpeg escaping, serialize each compiler-known file operand by logical asset ID and content
hash, or by role for scratch/output paths. Use that rule inside graph filters too, including font, subtitle
and LUT operands. Preserve literal text, filter order and every other argument. Compare the portable graph
and arguments on replay, then execute with paths bound to the verified local files.
Replay consumes the **saved** transcript, model response or generated asset at its
recorded step. The driving agent may call a model again to make a new edit, but that creates a different run.

Report the earliest divergent stage in JSON with the record, expected and actual digest, and first differing
revision, frame or audio block when available. Record per-frame hashes with timestamps/time bases and
per-block PCM hashes with format, rate, layout, start sample and sample count. Use a declared decode format
and fixed block boundaries for both comparisons. Compare the completed file’s SHA-256 separately. Report
whether project bytes, graph, decoded media/timing and container bytes each match. A metadata-only mux change
can leave every decoded sample equal. Save the original delivery even if the replay differs.

The footage alone cannot reconstruct which take the owner preferred or what an external model returned.
A complete bundle and matching originals can replay the recorded decisions without another model call.
Steps before recording began, unrecorded external actions, missing dependencies, nondeterministic hardware
filters and a different font shaper or codec build can prevent exact repetition. Prefer pinned software
filters and encoders for deliveries that require identical bytes. Treat an unavailable exact runtime as a
reported dependency failure. An explicitly requested comparison on another runtime records the difference.

**Replay acceptance test.** For each of the [two operation orders](layering.md#the-two-orders), render twice
from that order’s verified manifest in fresh processes. Use its exact inputs, tools, graph and encoder settings.
Require matching MP4 digests, decoded YUV frames, PCM samples and frame timing within each pair.
Between orders, require the specified picture difference and identical audio.

## 5. Compiling a render

### Steps

1. **Load.** Parse the YAML strictly, resolve media paths against the project file, `ffprobe` each media file
   once (cached in `.dalcy/probe/` by path, size, modification time, change time and inode; not cached on systems
   without the last two).
2. **Resolve times.** Convert every time to a frame number at `output.fps`. Place each clip on its track (pinned
   start, or end of the previous clip minus any transition). Report overlaps, `out` past the end of the source,
   `in >= out`, transitions longer than either clip, and keyframes outside the clip.
3. **Build the graph.** Assemble the base picture and sound. Evaluate each operation against the preceding
   state and compile the resulting graph, then attach the output chain. Produce one FFmpeg command and graph file.
4. **Write and run.** Write the graph to `.dalcy/graph.txt` and the full command to `.dalcy/render.sh` (with `--report`), then run
   `ffmpeg -/filter_complex .dalcy/graph.txt ...`. Progress comes from `-progress pipe:1` and is printed as
   percent of timeline frames.
5. **Check.** From task 3, run `verify` on the output. With `--report`, also write a contact sheet (section 6).

### Per-clip chain

Each media clip gets its own ffmpeg input, opened without `-ss`, so decoding starts at the first frame of the
source. The chain converts the source to `output.fps` and then selects frames by number. For a clip with `in: 1s`, `out: 4s` at 24 fps:

```
[3:v] setpts=PTS-STARTPTS, fps=24, trim=start_frame=24:end_frame=96, setpts=PTS-STARTPTS,
      scale=1920:1080:force_original_aspect_ratio=decrease, pad=1920:1080:-1:-1:black, setsar=1,
      format=yuv420p, <effects> [c3v];
[3:a] aresample=48000:async=1:first_pts=0, aformat=channel_layouts=stereo, apad=whole_len=192000,
      atrim=start_sample=48000:end_sample=192000, asetpts=PTS-STARTPTS, <audio effects> [c3a]
```

Source sample 0 is the sound at the time of the first video frame. `first_pts` is that frame's offset from the
start of the file in samples, so `aresample` pads or trims sound that starts at another time. `apad` fills sound
that stops before the clip ends. A clip without sound gets `anullsrc` of the same length. A clip's sample count is
the difference of the [sample boundaries](layering.md#evaluation-rules) of its first and end timeline frames.

The first `setpts` puts the first picture frame at zero before `fps` rounds timestamps, so a picture that starts
after the sound selects the same frames.

The picture length bounds `out`. Where a file records neither a picture duration nor a frame count, as is usual
for Matroska and WebM, the probe measures it from the picture's packet times, which reads the whole file once.
The container duration is never used: it also covers sound that runs past the picture.

`start_frame` is `in` times `output.fps`, counted from the first frame of the source, or from the seek frame below.

### Input seeking

Decoding from the start costs time on long sources: a cut 30 minutes into a file would decode those 30 minutes first.
A clip with `seek: true` opens its picture input with `-ss` instead, when the checks below pass. Without `seek: true`
a clip always decodes from the start. Set it only for a source the author knows has one frame format and a constant
rate from its first frame: no change of frame size, no lead-in that differs from the rest, no gaps in its timestamps.

The sampling check is a safeguard, not proof: on a source whose format changes mid-file it can miss a short flash, so
leave `seek` off for such a source.

Checks, in order. A clip that fails one decodes from the start, with the reason in the note below, and is not an error.

- The clip starts at least 12 s into its file, so the seek point is at least 10 s in. The seek point is 2 s before the
  clip's first source frame.
- The container is MP4 or Matroska, the two whose seeking is tested against decoding from the start.
- The source has a constant frame rate, its first picture frame has timestamp 0, and its time base holds each frame
  time exactly. 24 fps in Matroska's millisecond time base does not.
- A stabilized clip has its analysis already: the analysis pass always decodes the clip's range from the start, once,
  and is kept; only the second pass seeks, and the seek check runs it.
- The frame at the seek point has the timestamp that the rate gives (read with `ffmpeg -copyts` after the seek).
- The seek check passes: five frames of the clip (its first, quarter, middle, three-quarter and last), made by the clip's
  own filters, are decoded from the seek point and from the start and have the same hashes. The check decodes the file
  up to the clip and through it once, 4 s for a clip 29 minutes into a 640x360 file, and keeps the result in
  `.dalcy/probe` for the same file, project and clip. A failure is a full decode with the note `seek check failed`.

Every command that reads the project runs these checks before a clip seeks.

The seek point is the largest output frame `k` not after that margin for which `k` frames last a whole number of source
frames, so the output frame grid does not move. `-ss` is half a source frame early, so that source frame is the first
one read, and every frame number of the clip's picture chains is reduced by `k`. The sound stays on a second input
without `-ss`. `render`, `graph`, `still` and `sheet` take `--full-decode` to turn seeking off.

`graph` and `render` list one note per video clip, as `# ` lines in text output and in `notes` with `--json`:
`clip c: seek to frame 3600 (150.000 s)` or `clip c: full decode (<reason>)`.

### Per-track assembly

A track becomes one video stream and one audio stream:

- Hard cuts and gaps are joined with `concat` (gaps become `color` or `anullsrc` segments of the right length).
  Picture and sound use separate `concat` filters, so neither is padded to the length of the other.
- A transition joins two neighbours with `xfade=transition=<kind>:duration=<L>:offset=<O>` and
  `acrossfade=d=<L>`, where dalcy computes `O` as the length of the stream so far minus `L`.
- Later video tracks are built in `yuva420p` so their gaps and text backgrounds stay transparent.

`xfade` takes 4:4:4 pictures, so FFmpeg converts the 4:2:0 frames of a transition's clips to 4:4:4 and back, which
changes their chroma, for the frames outside the blend as well. A clip that takes part in a transition goes through the
same `format=yuv444p,format=yuv420p` pair (above the first track, the premultiply and unpremultiply pair) when a window
shows it without the blend, so a range or draft render has the frames of the full render.

`concat` gives all the runs of the first track the format of its first run. In a whole render that is 4:4:4 when a
transition comes first, and then every plain run after it is converted to 4:4:4 and back too; otherwise it is 4:2:0 and
only the transitions are converted. A window does not start where the track does, so on a first track with a transition
every run is put in the format the whole render gives it, by an explicit `format=`. This makes a window of such a
project, as a part of `--chunks`, a `--range` or a still, show the frames of the whole render, also when it starts in
the middle of a transition or in a plain clip after one.

The graph then has one `overlay` per upper video track, not one per clip.

A track with `blend` other than `normal` takes the step in `compile.BlendChains` in place of that `overlay`.
FFmpeg's `blend` ignores alpha and is wrong on YUV, so it mixes the two pictures in `gbrp`; the result goes back to
4:2:0 and is laid over the untouched picture below with the track's alpha, so a gap, a fade or an `opacity` decides how
much of the blend shows and a clear pixel leaves the picture below bit for bit. The track runs to the end of the window,
clear after its last clip. `blend` is for upper video tracks only. The `blend` check of `verify` renders a clip's middle
frame with and without the mode and warns when they match.

Process each picture layer at its own stage, over the then-current picture and within that stage’s video end.
Later time edits consume the processed output. Keep full canvas resolution until draft scaling or encoding.
[Evaluation rules](layering.md#evaluation-rules) define the graph semantics.

### Stacking, mixing and output

```
[t0v][t1v] overlay=eof_action=pass:format=auto [s1]; ...
[t0a][t1a][t2a] amix=inputs=3:normalize=0:duration=longest [mix]
[mix] loudnorm=I=-16:TP=-1.5:LRA=11:measured_I=...:linear=true [outa]
```

`amix` divides every input by the number of inputs unless `normalize=0` is set. The loudness step runs only when
`output.loudness` is set: dalcy renders the mix once with `loudnorm` in measure mode (audio only, fast), then
passes the measured values into the final render. Check the result against the loudness tolerance in section 6.

### Output codecs and containers

The tables in `internal/project/codec.go` are the only place that names an encoder, so the compiler, the checks and
the guide read the same values. The container comes from the extension of `output.file`.

| `output.video.codec` | Encoder | `crf` (default) | `preset` (default) | `--chunks` |
|---|---|---|---|---|
| `h264` | libx264 | 0-51 (18) | x264 names (`medium`) | yes |
| `h265` | libx265, tag `hvc1` in MP4 | 0-51 (22) | x264 names (`medium`) | yes |
| `av1` | libsvtav1 | 0-63 (30) | `0`-`13` (`8`) | refused |
| `vp9` | libvpx-vp9 with `-b:v 0 -row-mt 1` | 0-63 (30) | `0`-`8` as `-cpu-used` (`2`) | refused |

Every `--draft` render writes MP4 with software H.264 (`yuv420p`), AAC at 48 kHz and faststart. It uses the H.264
`ultrafast` preset. H.264 and H.265 projects keep their configured CRF, capped at 51; other codecs use H.264's default
CRF. Drafts ignore project video profiles, hardware encoders, audio codecs, audio bitrates, sample rates and output
extensions. Full renders use the project settings.

Three more video codecs are for editing and archive. They take `output.video.profile` in place of `crf` and `preset`,
and a project that sets `crf` or `preset` with one, or `profile` with another codec, is refused when it loads.

| `output.video.codec` | Encoder | `profile` (default first) | Pixel format written | `--chunks` |
|---|---|---|---|---|
| `prores` | prores_ks | `hq`, `proxy`, `lt`, `standard`, `4444`, `4444xq` | `yuv422p10le`; `4444` and `4444xq` `yuv444p10le`, which ffprobe reads as `yuv444p12le` | refused |
| `dnxhr` | dnxhd, `dnxhr_*` | `hq`, `lb`, `sq`, `hqx`, `444` | `yuv422p`; `hqx` `yuv422p10le`; `444` `yuv444p10le` | refused |
| `ffv1` | ffv1, level 3 | `420`, `422-10`, `444` | `yuv420p`, `yuv422p10le`, `yuv444p` | refused |

The compiler always passes the profile's pixel format, because prores_ks converts any other format to `yuv422p10le`
without a message and dnxhd writes no file for a format its profile does not take. dnxhd also writes nothing below
256x120, so the loader refuses a smaller `output.size`. ffprobe reports
a profile name for ProRes and DNxHR and none for FFV1. FFV1 writes nothing below 4x4 for some pixel formats, so the
loader refuses a smaller size. Each profile has a worst size per pixel and a least frame size, measured from noise and
a solid color at sizes from the codec's smallest picture to 1920x1080. The loader refuses a project whose size bound
passes `MaxEditFileBytes` (64 GiB) before ffmpeg runs. The bound is an upper limit, not a prediction, and every term is a
named constant. A frame is the larger of the two measured sizes, with the picture padded to whole 16x16 blocks for ProRes
and DNxHR, 4096 more bytes for DNxHR (it rounds every frame up to a multiple of 4096), and the container's overhead, all
times `EstimateSafety` (2). PCM sound is its exact sample size plus 2%. AAC and Opus sound is `EstimateSafety` times the
most a second per channel the encoder wrote at any accepted rate when asked for more than it writes (525 and 224 kb/s,
`AudioCodec.MaxKbpsPerChannel`). A fixed `FileOverheadBytes` covers the file's header.

A `--chunks` render writes the picture as MPEG-TS parts and the sound as one temporary file: `.m4a` for AAC and `.mka`
for the others, since the M4A muxer writes only AAC. `project.ChunkRefusal` decides each video, sound and container
cell before any part runs: AAC joins into `.mp4` and `.mov`, and PCM into `.mov`. Opus is refused, because its joined
sound does not decode to the samples of a full render (`AudioCodec.NoChunks`). Matroska is refused, because a joined
Matroska file reports no length and the join check cannot pass. A test compares the decoded sound of every accepted cell
with a full render's, sample for sample.

`output.audio.codec` also takes `pcm16`, `pcm24` and `pcm32f` (signed 16 and 24 bit and 32 bit float, little endian),
which have no `bitrate`. `.mov` holds `h264`, `prores` and `dnxhr` with `aac` or PCM, and `.mkv` also holds `ffv1`
and PCM. ProRes in MP4 writes no file, so `.mp4` and `.webm` refuse the edit codecs and PCM.

`output.audio.codec` is `aac` (192k default) or `opus` (libopus, 128k default). Each audio codec's row lists the
`audio_rate` values and mix layouts it writes as they are, and `AudioCodec.Output` is the one rule the loader, the
encoder arguments and the format check read. A rate outside the row is refused when the project loads, never
resampled. FFmpeg's AAC encoder fails at rates outside the MPEG-4 list (30000 and 192000, for example). libopus
encodes from 8000 to 48000 Hz, but an Opus file always plays and probes at 48000 Hz, so Opus takes only 48000. Every
mix is stereo. `.mp4` holds `h264`, `h265`, `av1` and `vp9` with `aac` or `opus`, and `.mkv` holds those too;
`.webm` holds `av1` or `vp9` with `opus`. A file name that is none of the three keeps working for `h264` with `aac`.
`-movflags +faststart` is added for `.mp4` and `.mov`. The picture graph is the same for every codec.

The same crf does not give the same quality or size across encoders. dalcy does not offer bitrate targets or two-pass
encoding. AV1 and VP9 render several times slower than H.264 at their default presets. With the pinned FFmpeg, two
renders of a 3 s test project gave the same video and audio packets for all four encoders. MP4 files matched byte for
byte. `.mkv` and `.webm` files did not, because the Matroska muxer writes random IDs into each file.

### Hardware encoding

`output.video.hardware: nvenc` replaces the software encoder with the codec's NVENC encoder (`VideoCodec.NVENC` in
the codec table). The picture graph is the same; only the encoder arguments change
(`-c:v h264_nvenc -preset p5 -cq N -rc vbr -b:v 0`). `crf` is the constant quality value, 1 to 51 (0 means
"automatic" to the encoder), and `preset` is `p1` to `p7`. Software projects keep their arguments.

| `output.video.codec` | Encoder | `crf` default | Smallest size | Largest size |
|---|---|---|---|---|
| `h264` | `h264_nvenc` | 22 | 146x50 | 4096x4096 |
| `h265` | `hevc_nvenc` | 27 | 130x34 | 8192x8192 |
| `av1` | `av1_nvenc` | 30 | not in the table | not in the table |
| `vp9` | none | | | |

The size edges come from a sweep of one-frame encodes at even sizes with `-pix_fmt yuv420p` on an RTX 4070 SUPER
(driver 610.88 under WSL2): `h264_nvenc` opens from 146 wide and 50 high and fails at 4098; `hevc_nvenc` opens from 130
wide and 34 high and fails at 8194. The `av1_nvenc` row holds no size limit and its default is not measured. Whether
an encoder opens depends on the machine, driver and ffmpeg build, so dalcy decides at run time with a real one-frame
encode and refuses with the reason when it cannot open. On that GPU on 2026-12-10, `av1_nvenc` first failed with "No
capable devices found", then opened later the same day with ffmpeg n9.1-16-gc287508: a one-frame encode and `check`
exited 0, and a 96-frame render passed `verify` in 5 of 5 runs. The loader refuses what the table
refuses without a mode: a codec with no NVENC row and a `crf` or `preset` outside the ranges. `check` and `render`
refuse `output.copy` with hardware as `copy_output`, since a copy writes no encoding.
`--chunks` is refused too (parts that separate encoder sessions write are not shown to join exactly).

The picture size is checked where the mode is known. `project.EncodedSize` gives the size a full render encodes.
`compile.HardwareRefusal` applies the table's size range to that picture and opens the encoder with one real picture,
because a name in `ffmpeg -encoders` does not show that the encoder opens. Full `render` and `check` call it; drafts
always use software H.264 and do not check the project's hardware encoder. `still`, `sheet`, `graph` and other commands
that load a project never apply the hardware size rule. `verify` has no hardware check: whether a file came from NVENC shows only in an encoder tag that some
containers do not write, so a check would not be exact on every correct render. Hardware output is not repeatable
across GPUs and drivers; only the software path keeps byte-identical renders.

### Copy cut

`output.copy: true` makes `render` copy one clip's streams into an `.mp4` without decoding or encoding them. It
skips the compiler: `compile.CopyCut` decides, from the loaded timeline and a keyframe scan of the source, whether the
project can be copied and gives the ffmpeg arguments (`-ss`, `-i`, `-t`, `-c copy`). `render`, `check`, the
`copy_cut` verify check and the guide all read its answer, and the refusal table `compile.CopyRefusals` lists every
reason it refuses. It never falls back to an encode.

A copy starts at the last keyframe at or before `in`, and the picture and the sound both start there, so the first
pictures show the frames between the keyframe and `in`. It ends at a packet time in decoding order, so it keeps up to
the source's picture delay (`has_b_frames`) more pictures after `out`. The scan reads from one second before `in` to one
second after it, at most `ffmpeg.MaxScanPackets` packets, and a source with keyframes further apart is refused before
anything grows with the file's length. Only MP4 and MOV sources are copied, to `.mp4`: in the measured FFmpeg a copy
from Matroska did not stop at its end, and a copy into Matroska started its sound 80 ms before its picture.
`compile.CopySweep` holds the figures the sweep in the tests measured, and the guide states them.

### Keyframes into formulas

dalcy turns a list of keys into one ffmpeg expression. The title in the sample has y keys 0 s → 120 and
1 s → 0 with `ease: out`, and starts at 0.5 s on the timeline. Its `overlay` y option becomes:

```
y='if(lt(t-0.5,0), 120, if(lt(t-0.5,1), 120+(0-120)*(1-pow(1-(t-0.5)/1,2)), 0))'
```

Each catalog entry records what `t` means for its filter, because it differs:

- In a per-clip chain after `setpts=PTS-STARTPTS`, `t` is time from the clip's start.
- In `overlay`, `t` is timeline time, so dalcy subtracts the clip's start.
- In `drawbox`, `t` is the box's line thickness.
- Some filters evaluate their expressions once unless told otherwise: `scale` and `eq` need `eval=frame`, and
  `volume` needs `eval=frame`.

An option that takes no expression but can change while running (flag `T` in `ffmpeg -h filter=<name>`, such as
`colorchannelmixer` `aa` for opacity) is sent its value frame by frame with `sendcmd`. An option with neither gets a constant value only; `check` reports an animated
value for it as an error.

Volume keys are written in dB and interpolated in dB, then converted: `volume=eval=frame:volume='pow(10,(<dB
expression>)/20)'`.

### Effect catalog

The catalog is Go code: one entry per effect, giving its parameters, which are animatable, the filters it emits,
and its test. The first version has these:

| Effect | Parameters (animatable in bold) | ffmpeg |
|---|---|---|
| `transform` | **x**, **y**, **scale**, **rotate**, `follow`, anchor | `scale` with `eval=frame`, `rotate`, `overlay` x/y onto a transparent canvas |
| `opacity` | **value** | `format=yuva420p`, `colorchannelmixer` `aa` |
| `crop` | w, h, **x**, **y** | `crop` |
| `color` | **exposure** (stops), **contrast**, **saturation**, **gamma**, **temperature** (kelvin), `mask` | `exposure`, `colortemperature`, `eq` with `eval=frame` |
| `curves` | `master`, `red`, `green`, `blue`: `[in, out]` points from 0 to 1, each `in` rising to a distinct 8-bit index (`in` × 255, cut to a whole number), `mask` | `curves` |
| `lut` | `file`, `mask` | `lut3d` |
| `balance` | `shadows`, `mids`, `highlights`: `red`, `green`, `blue` offsets from -1 to 1; `keep_lightness`; `mask` | `colorbalance` |
| `vignette` | `strength` (0.05 to 1); `mask` | `vignette` with `dither=0` |
| `blur` | **radius** (Gaussian sigma in output pixels, 0 to 200, at least one key above 0), `mask` | `gblur` with `sigma` and `sigmaV` sent together by `sendcmd` |
| `sharpen` | `amount` (0.1 to 5), `size` (odd, 3 to 23, default 5), `mask` | `unsharp`, luma only; constant, because `unsharp` takes no commands |
| `mosaic` | **size** (square pixel blocks, 8 to 128), `mask` | `pixelize`, limited by the same matte or window as other masked grades |
| `fade_in`, `fade_out` | length | alpha as for `opacity`, `afade` |
| `volume` (clip field) | **dB** | `volume` with `eval=frame` |
| `audio_eq` | `bands`: up to 8 of `type` (`highpass`, `lowpass`, `peak`), `freq` Hz, and for `peak` `gain` dB and `q` | `equalizer`, `highpass`, `lowpass` |
| `chroma_key` | `color` (#RRGGBB), `similarity` (0.01 to 0.5, default 0.1), `softness` (0 to 0.5, default 0.05), `spill` (0 to 1, default 0), `garbage` | `chromakey`, `despill`, `geq` |
| `luma_key` | `luma` (0 to 1), `tolerance` (0 to 1, default 0.1), `softness` (0 to 1, default 0.05), `garbage` | `lumakey`, `geq` |
| `shape_mask` | `shape`, `x`, `y`, `w`, `h`, `feather`, `invert`: a window of the clip's own picture; or `matte`, `invert` | `geq` on the alpha plane; `alphamerge` for a matte file |
| `stabilize` | `smoothing` (time, default 0.5s, at most 5s and 1000 frames), `zoom` (`auto`, or percent from 0 to 50) | `vidstabdetect`, `vidstabtransform` |
| `hum` | `freq` (50 or 60), `harmonics` (1 to 8, default 4), `width` Q (5 to 100, default 30) | `bandreject`, one per multiple |
| `denoise` | `method` (`fft`, default, or `nlm`), `strength` (0.01 to 1), `floor` dB (-80 to -20, default -50; `fft` only) | `afftdn`, `anlmdn` |
| `video_denoise` | `method` (`hqdn3d` by default, or `nlmeans`), `strength` (0.1 to 1, default 0.5) | `hqdn3d`, `nlmeans` |
| `duck` (track) | `key` track name, `amount` dB (1 to 40), `attack` ms (default 20), `release` ms (default 400) | `compand`, `sidechaincompress` |
| `blend` (track) | one of the modes in `project.BlendModes`, default `normal` | `blend` in `gbrp`, `alphaextract`, `alphamerge`, `overlay` |
| `filter` | raw ffmpeg filter text | inserted as written with a validation warning |

`color`, `curves`, `lut`, `balance`, `vignette`, `blur`, `sharpen` and `mosaic` change the clip's source picture, in the order the
clip lists them, before bars are added around it and before `transform`, `opacity` and fades.

`balance` and `vignette` are constants. `colorbalance` weighs an offset by the lightness of the whole pixel, not by the
color's own level, and its zones overlap: shadows fade out at a quarter of the range, highlights are full from about
0.4. It is not the lift, gamma and gain math of a grading suite. `vignette` has no feather, shape or centre, and its
dither is off because its random numbers carry on from frame to frame, which would make parts of a chunked render differ.

### Masks

`color`, `curves`, `lut`, `balance`, `vignette`, `blur`, `sharpen` and `mosaic` take a `mask` field that limits where the change shows. A mask has a `qualifier`, a
`window` or both, and `invert`:

```yaml
effects:
  - color:
      exposure: 0.5
      mask:
        qualifier: {hue: [190, 250], sat: [0.2, 1], luma: [0.3, 1], soft: 0.05}
        window: {shape: ellipse, x: 560, y: 200, w: 800, h: 400, feather: 40}
  - curves: {master: [[0, 0], [1, 0.8]], mask: {window: {shape: rect, x: 0, y: 0, w: 960, h: 1080}, invert: true}}
```

`qualifier` picks pixels by the color they had before the change. `hue` is in degrees (a range whose first value is
the larger runs through 0, so `[340, 20]` is red), `sat` is HSV saturation and `luma` is Rec. 709 luma of the
gamma-coded values, both from 0 to 1. A gray pixel has hue 0. At least one range is needed, and an axis left out picks
everything. `soft` (0 to 0.5, default 0) is how far outside a range a pixel is still partly picked, as a fraction of the
axis (of 360 degrees for hue). The qualifier and the window multiply, so a pixel must be in both. `window` is a power window: `shape` is `rect`, or `ellipse` filling the same box, in whole pixels of the output picture
from the upper left (`x`, `y`, `w`, `h`), inside the picture. `feather` (pixels, 0 to half the smaller side, default 0)
is how far inside the edge the matte takes to rise from 0 to 1. A hard rectangle covers exactly the pixels from `x` to
`x+w` and from `y` to `y+h`, not including the far edges. `invert: true` swaps inside and outside. A window is placed
in the output picture, whatever the size of the clip's own picture, so bars from fitting do not move it.

On a clip's effect, `x`, `y`, `w` and `h` of a window may each be a list of keys `{at, value, ease}`, with whole pixels as
values and `at` from the clip's start, as for any animatable value. The window then moves and changes size with them. It
must stay inside the picture at every frame, which `check` tests frame by frame, since the four edges may have keys
at different times. `shape` and `feather` do not change over the clip. A mask with a keyed window takes no `qualifier`
(an ffmpeg expression has ten slots, and the qualifier uses seven), and a window of a `layer.add` effect takes no keys.
A moving edge is placed between pixels, so it stays hard-edged only on whole pixels: set a `feather` for a soft edge. The
matte costs more with keys, because `geq` works the curves out for every pixel: about twice the render time of a fixed window
at 1920x1080.

The matte is made for each frame with `geq` on a copy of the picture, and each masked change is merged with the picture
as it was by `maskedmerge`. The merge is done in 4:2:0, the format the picture is padded and encoded in, and the matte
is copied to every plane, at half size for chroma. The samples the matte leaves out are not converted, so they come out
as they went in, whatever their chroma. Merging in `gbrp` or `yuv444p` would resample them. A chroma sample covers
2×2 pixels, so a pixel beside a hard edge on an odd pixel can show its neighbour's color: put an edge on an even pixel
to keep it exact. A clip with a mask is kept in 4:2:0 after its last grade, so that the pad places its picture on an even pixel, which the
matte follows. A mask works on video and color clips; an image or text clip has transparency that the 4:2:0 merge would
convert, and `check` refuses it. `feather` is a distance in pixels from the edge, found to first order for an ellipse. A draft scales
the finished picture, so its edges are the full picture's edges scaled.

### Following a track

dalcy does not track: ffmpeg's `find_rect` lost real faces after 24 to 100 frames. An outside tracker follows a point in
the picture and writes a JSON file, and `follow: {file, offset}` makes a clip or a window move with it. `follow` is a field
of `transform`, and of the window of a `mask`, a `shape_mask` and a key's `garbage` matte; the resolver reads the file and
turns it into the same keys that `x` and `y` take, so the compiler, `verify`, the OTIO export and chunked renders see
ordinary keys.

The file is `{"points": [{"t": 0, "x": 812.5, "y": 301}, ...]}`. `t` is seconds from the start of the clip that carries
`follow`, as the clip plays, and `x` and `y` are pixels of the output picture, so fitting and speed are not mapped: the agent
tracks a render of the clip's span. Points rise in time; there are 2 to 20000, at least 2 of them within the clip, in a file of
at most 4 MB, on a clip of at most `MaxTrackFrames` (100000) frames, since a position is held for each frame. Before the first point and after the last, the position holds, and between points it is linear. The file is read
at resolve time, named in the project like a lookup table, and a chunked render's identity covers it. An
empty, unreadable or malformed file, a point outside the ranges above, or a window the track takes out of the picture is
refused with the file and the field.

A `transform` with `follow` has no `x` or `y`: the clip moves by how far the point has moved from its first frame, plus
`offset` (`[dx, dy]`), so it rests where it was placed at the start. A window with `follow` has no `x` or `y` and a fixed `w`
and `h`; its centre is on the point plus `offset`, rounded to whole pixels. A window of a `layer.add` effect cannot follow.

The per-frame positions become keys by Douglas-Peucker: a frame is dropped when a straight line between its kept neighbours
holds its value to within `TrackTolerance` (0.5 px), with every ease `linear`. A track that needs more than `MaxTrackKeys`
(1000) keys is refused, naming the count. A curve of more than 60 keys is written into the expression as a balanced tree of
`if`, not a chain, since ffmpeg's parser accepts about 70 levels of nesting; shorter curves are written as before.

No check asks whether the point sits on the subject: a check would have to find the subject, which dalcy cannot do, and
reading the render's own pixels could warn on a correct render. `window_motion` still compares the matte with the keys.

### Matte files

dalcy does not segment: the pinned FFmpeg has no neural-network filters. An outside model that cuts out a subject writes a
video of the matte, and `matte: {file}` makes it the mask. It stands in for the `window` and `qualifier` of a grade's
`mask`, and for the window of a `shape_mask`; `invert` swaps inside and outside as it does for a window. A matte stands
alone in its mask. A layer effect can use a matte at output size; its frame 0 matches the first frame of the layer
effect's range.

The file's luma is the matte: white shows the picture or the change, black does not, in the range the file says it is
coded in (limited range is expanded to full by a `lut` on the luma plane, which is taken as coded, since no scale filter expands a gray stream). An alpha channel is ignored. The matte is in the clip's fitted picture,
the picture after it is scaled to the output and before any bars, and the file is scaled to the actual size of
that picture, so the file is not placed, only fitted. A grade or layer mask scales it with `scale=w=rw:h=rh`, not with
`scale2ref` and a `nullsink`, because FFmpeg 9.1 can loop forever when a preview range closes only one output of `scale2ref`. Frame 0 of the file is the clip's first frame as it plays, as with
`follow`, so speed is not mapped and a cut shows the frames a whole render has. A layer does not know the clip under it, so
the matte of a layer's mask takes a `speed` of its own, a constant like a clip's, and `from`, the source frame k after the
clip's `in` that the file starts at. The file holds the source at normal speed. The layer starts at clip frame
j = ceil(k × q/p), the first one that shows source frame k or a later one, and its frame n shows matte frame
floor((j + n) × p/q) - k, through `retimeFrames`, the chain that plays the clip. The file needs only the frames shown.
`fps` resamples the file to the project
rate.

`source` on a clip's matte is the time in the clip's media file that frame 0 of the matte belongs to. The matte is then played by
the clip's own `Retime` from the clip's `In`, so each picture has the matte frame of the source frame it shows, after a trim, a
split, a constant speed or a speed ramp. The program's rate can differ from the source's: `fps` then drops or repeats source
frames, chosen by their timestamps. So before `fps`, `setpts` numbers the matte's frames as frames of the media file, in that file's
time base, and `fps` drops the same ones from both. A matte of another rate than its source is placed by time.
Matroska rounds times to milliseconds, and dalcy does not read how a file whose first frame starts late was rounded, so there the
matte can be one source frame off; the mask should be a little larger around the face, with a higher `--matte-padding`.
`MatteSource.shown` works out, by the rule of `fps`, which source frames the clip's first and last program frame show, and the
resolver refuses the clip when the file lacks one of them. It also refuses a clip that is not
media, and `smooth`, whose added pictures lie between two source frames. `dalcy detect` reports the value as `matte_source`. dalcy
cannot tell where a matte without `source` was made, so that one keeps starting with the clip. A layer's matte has `speed` and
`from` instead.

dalcy refuses a matte when ffprobe's nominal and average frame rates differ. A Matroska file can report equal rates
even when its timestamps vary. With no stored frame count, dalcy estimates coverage from the picture duration at the project
rate.

One function, `matteSource`, reads the file for every stage. It opens the file from its first frame, once for each use,
and `trim` takes the clip's frames, so a part of a chunked render is exact. `shape_mask` puts the scaled matte in the
picture's alpha with `alphamerge`; a grade's mask gives it to `maskedmerge` as the matte, at half size for 4:2:0 chroma, as
a window's is.

One function, `matteFormat`, decides the range, whether the luma is a plane, and the frame count at the project rate, and the resolver and the filter both read its answer.
The resolver refuses, naming the file and the field: a file that is missing, empty, over `MaxMatteBytes` (1 GiB), without a
picture or unreadable to ffprobe; one of more than `MaxMattePixels` (3840x2160) a frame; one whose width over height is
more than `MatteAspect` (1%) from the clip's own; one with fewer frames at the project rate than the clip; a clip of more
than `MaxMatteFrames` (100000) frames. These are tested before the file is decoded, so the work the matte can ask for is
bounded. The file is named in the timeline's `MatteFiles`, so a chunked render's identity covers it, and the
OTIO export carries the file in the effect's `mask`. A project without a matte is written and rendered as before.

`verify` runs the `matte` check: the matte read at the file's own size, through `matteSource`, is black in every frame of
the clip the program shows, so a `shape_mask` clears the whole picture and a grade's mask changes none of it. Where the
light falls is not judged, since that would need the subject found.

### Speed

A retimed clip's chain keeps the source frames its piece needs (`trim`), gives each source frame k the output slot
`ceil(k × q/p)` with `setpts`, and lets `fps=round=down` do the rest: it keeps the last frame that lands in a slot and
repeats the last frame into a slot with none, which is source frame floor(j × p/q) at output frame j. `tpad` repeats
the last frame to the end of the piece. A piece cut from a clip therefore shows the frames the whole clip does.

The sound of exactly the clip's source range is read as if its sample rate were the output rate times the speed
(`asetrate`) and resampled to the output rate (`aresample`), with silence after the range so that the resampler gives out its last stretch, cut to the range's length and then padded or cut to the clip's exact sample count. Sound
plays like tape: its pitch follows the speed, and its length is the range's divided by the speed, whatever the length of
the range. No sound from outside the range is read. Pitch-preserving time stretch is the `pitch` effect with `keep` (see
Pitch), because `atempo` loses the end of short inputs and fails some renders on the pinned FFmpeg. The sound effects, fades and volume that follow
count samples of the retimed clip. `verify` does not compare a retimed clip's sound with the source at equal times, so
it gives no silence warning for it. A word that a caption takes from the clip's media is kept only where it starts
before the source out point, even when the rounded-up last frame of the clip lasts past it.

A ramp's slots are exact. Speeds are whole thousandths and keys fall on whole frames, so the source position after u
frames of a piece is a fraction with a known denominator. Source frame k starts at the first output frame at which that
position reaches k. A closed form with a square root gives the neighbourhood, and whole-number sums, which a double
holds exactly, pick the frame. The loader and the graph take the same steps, so a frame on an exact boundary is never
pushed to the next one by rounding. A ramp's sound is built in groups of 6 output frames, each with the exact source
samples its frames cover, resampled at that group's constant ratio and joined, so its pitch steps with the speed. The
last group plays for as long as the rest of the range takes at the ramp's speed, and its remaining samples are silence. A ramp must last at least 4 output frames and have its first two keys at
least 2 frames apart; `check` refuses a shorter one, because the first frames of such a ramp are not placed by the slot
of each source frame.
A speed key may be at most 50,000 output frames from the clip's start, so that the whole numbers that the graph compares
stay below 2^53, which a double holds exactly.

### Pitch

`pitch: {semitones, keep}` changes the pitch of a clip's sound. `semitones` runs from -12 to 12 in hundredths; the
pitch factor is 2^(semitones/12). Without `keep`, the sound plays as `speed` says, like tape, and the factor is applied on
top with `rubberband=pitch` over the clip's samples (a speed ramp works too). With `keep: true` on a clip with a
constant speed, the source range is read, followed by silence, and `rubberband=tempo=P/Q:pitch=f` plays it at the
speed with the source's pitch. `keep` on a clip with no speed or a ramp is refused.

Both forms read the clip's whole source range and cut to the clip's exact sample count, as `retimeSound` does, so a
piece cut from the clip and a chunk of a render get the samples of the whole render. Rubberband's window is a fixed
number of samples and its output wanders in time and level for short sound, so `PitchLimits` is the one table of what
`check` accepts: an audio rate of at least 44,100 Hz, a speed from 0.7 to 2 on every key, and a shift of at most 12
semitones. The table's delay and level bounds (`MaxDelayMS`, `MinLevel`, `MaxLevel`) are the measured worst case of a sweep of that one fixture, over
a 0.3 s 440 Hz tone burst at amplitude 0.4, against where its speed puts it and the source's amplitude, with room for settings the sweep did not draw. The sweep covers
a dense grid at 48 kHz, a coarser one at 44.1, 96 and 192 kHz, and seeded random settings, and the table records its
worst case and its size; the sweep test fails when any setting passes a bound or the record is below what it finds. Other sound differs: a 15 kHz burst at 2x with `keep` had 5.34 times the peak of the render with the same speed and no pitch effect (decoded files compared; against the source's amplitude the table records `HighKeepLevel` and `HighTapeLevel`), so the figures say nothing about it. Beyond the table the delay reaches 198 ms (8 kHz, -24) and the level falls 24 dB (speed 16). A clip
with `pitch` is not compared with its source at equal
times (`SoundChanged` is true for it, as for a retimed clip), so the hum, denoise, compress and silence checks skip
it. There is no pitch check: a check would have to track the pitch of the source and of the render, which is not
exact on noise, chords or silence. `pitch` works on at most `MaxPitchSeconds` of the clip's length and of its source
range. The OTIO export refuses a clip with `pitch`. The effect needs an FFmpeg built with `rubberband`; the pinned
build has it.

### Keying

`chroma_key` and `luma_key` make part of a clip's picture transparent, so the tracks below show through. `chroma_key`
clears the pixels that are near one color:

```yaml
- name: over
  kind: video
  clips:
    - id: actor
      media: greenshot
      effects:
        - chroma_key: {color: "#348f3e", similarity: 0.1, softness: 0.03, spill: 0.5}
```

`similarity` is how far from `color` a pixel is still cleared, and `softness` is the width of the ramp from cleared to
kept past that. The distance is in the picture's chroma (U and V) alone, so a darker or lighter shade of the key color is
cleared too and a dark pixel with no color is kept. `spill` takes the key color's cast out of the pixels that are kept:
`despill` of type `green` or `blue`, whichever the key color is mainly, with `spill` as its `mix`. The key values are
constants.

`luma_key: {luma, tolerance, softness}` clears the pixels whose luma is near `luma`: `lumakey` with `luma` as its threshold.
It reads the picture converted to full-range BT.601 (the conversion described after this paragraph), so 0 is the black and 1
the white of the source whether it is coded in limited range (16 and 235) or full range, and the luma of a saturated color is
its BT.601 luma whatever matrix the source is coded in. `luma` is required. `tolerance` is how far from `luma` a pixel is still cleared and `softness` the width of
the ramp past that. `luma: 0` with a tolerance clears the shadows of a shot on black, and `luma: 1` the highlights of one on
white. A luma key is constant too and has no spill.

Either key takes a `garbage` matte, a window of the picture the key keeps, so that what lies outside it is cleared whatever
the key found there: `garbage: {shape: rect, x: 400, y: 0, w: 1100, h: 1080, feather: 12}`. Its fields are those of a
`mask` window (`shape`, `x`, `y`, `w`, `h`, `feather`), placed in output pixels, with `x`, `y`, `w` and `h` taking keyframes
counted in the clip's frames, so the matte can follow a moving subject. `invert: true` clears the inside of the window
instead, which drops something that stands within the frame. The window has a size and lies inside the output picture, so no
window is empty. An unfeathered rectangle over the whole picture changes nothing, and the same rectangle inverted clears all of it; a
feather fades the picture's own edge too. The matte
multiplies the key's alpha: one `geq` on the alpha plane, after the key and its despill, copies the other planes as they are
and gives the pixels inside the window the alpha the key left and the pixels outside it 0, with a linear ramp inside the
edge as wide as `feather`. The keys are counted from the clip's own frames, as a mask's are, so a cut or a part of a chunked
render shows the window where the whole render has it. `key_coverage` measures the key without the matte, so a bad key is
not hidden by a tight window. The matte is a rectangle or an ellipse; a shape drawn by hand is not taken.

### Shape mask

`shape_mask` cuts a clip's own picture to a window, so the layers below show through outside it: `shape_mask: {shape:
ellipse, x: 460, y: 140, w: [{at: 0s, value: 1}, {at: 2s, value: 1000}], h: [{at: 0s, value: 1}, {at: 2s, value: 800}]}`
is a circle that grows over the clip and reveals it. Its fields, the placement in output pixels, the keys counted in the
clip's frames, `feather` and `invert` are those of a key's `garbage` matte, and it is drawn by the same `geq` on the alpha
plane. The window has a size of at least one pixel, so a reveal starts from a one pixel window, and its edges move in whole
pixels. The mask runs on the fitted picture after the clip's grades, which see an opaque picture, and before the bars, so
bars and gaps stay transparent; `transform`, `opacity`, fades and transitions then act on what is left. The keys are counted
from the clip's own frames, so a cut or a part of a chunked render shows the window where the whole render has it.

`check` refuses `shape_mask` on a clip on the first video track, on an image, text or color clip, on a file with an alpha
channel, and together with a key (a key takes `garbage` instead). A clip takes one. `verify` adds no measure of its own
beyond `window_motion`, which draws the keyed window's matte from the expression the render uses and compares it with the keys.
The black-picture check leaves a masked clip out, as it does a keyed one, and a blend over a masked clip is reported as not
measured, because the mask may leave too little of the clip to compare. The filter has its own `format=yuva420p`, so a
clip that went through a video denoiser or a grade is masked as any other.

The key works on the clip's fitted picture, after the speed and the scale and before the bars and the grades, so the
grades, `transform`, `opacity` and the fades act on the picture that is left, and the bars and gaps stay transparent. The
picture keeps the format and chroma resolution of its source until the key. It is then converted to full-range 4:4:4 in
BT.601, with the matrix and range the source is coded in named to the converter, so that the key sees the chroma at full
resolution and the key color means the color it says (the filters read an RGB color as BT.601 full range). The result is
converted back to the source's matrix and range, in the 4:2:0 that an upper track is padded and encoded in. A transition on
the keyed clip blends its transparency as it does any upper-track clip's.

`check` refuses a key on a clip on the first video track (nothing is below it to show through); on an image, text or color
clip, which has no picture from a file; on a source that is not YUV, or whose color matrix is not tagged `smpte170m`,
`bt470bg` (both BT.601) or `bt709`, or whose range is not tagged `tv` or `pc` (these are the codings rendered and tested; BT.2020
and an untagged file are refused; `probe` shows the tags, and a file is tagged when it is encoded); on a file with an alpha channel (by pixel format or the `alpha_mode` tag), whose
own transparency the key would mix with its own; together with `stabilize`, which works on the first track only; and
together with a masked grade, which merges in 4:2:0 and is not defined on transparency. A clip takes one key, chroma or luma. `spill` is
refused when the key color is neither mainly green nor mainly blue, and a list of keyframes for a key value is refused.

### Stabilizing

`stabilize` removes camera shake from an opaque video clip on the first video track, in two passes. Pass 1 plays the
clip's whole range (`in` to `out`, at the output rate and size) through `vidstabdetect` (shakiness 5, accuracy 15) to
nowhere, and keeps its motion file in `.dalcy/stab/`. Pass 2 is `vidstabtransform` in the clip's chain, over the same
whole range and before the other picture effects and the bars, and then the piece that the window needs is cut from
it. A piece that a `range.cut` leaves therefore moves as in the whole clip. `smoothing` is the time on each side of a
frame over which the camera path is averaged: longer keeps slow pans and removes slower shake. `zoom: auto` zooms in by
the least amount that keeps the moving picture inside the frame, and a percent zooms in by that much; the edge a move
uncovers shows the previous picture. Pass 2 needs the motion file, so `graph`, `still`, `sheet` and `render` run pass 1
first when it is missing; `check` does not.

The motion file is named by a hash of the media bytes, `in`, `out`, the output size and rate, the detection
options and the ffmpeg version, followed by the SHA-256 of its own bytes. The graph names that file, so a different
analysis gives a different graph, and a file whose bytes do not match its name is made again. `smoothing` and `zoom`
are not part of the key: they only change pass 2.

`check` refuses `stabilize` on a clip that is not a video file, that is on an upper track (its picture is composed
over transparency), whose file has an alpha channel, that has a `speed` field, or that also has a masked grade (the
mask window is placed on the fitted picture that stabilizing moves). `smoothing` and `zoom` must be finite numbers
in range. Tracking, rolling-shutter repair and horizon lock are not done.

### Video noise reduction

`video_denoise` removes grain from an opaque video clip (`denoise` is the sound effect). `method` is `hqdn3d`, the
default, which also averages over neighbouring frames, or `nlmeans`, which works on one frame and is slow: 20.5 s
for 3 s of 540p. One `strength` from 0.1 to 1 sets the filter's own numbers through one table in the compiler, which
`dalcy guide` prints. The filter runs on the fitted picture before `vidstabtransform`, the key, the grades and the
bars. `hqdn3d` keeps state from frame to frame, so the clip's chain starts at its first frame and the piece is cut
from the result, as for stabilizing; a part of a `--chunks` render or a piece cut by a `range.cut` shows the frames of
the whole clip. `check` refuses a clip that is not a video file, whose file has an alpha channel, that has a `speed`
field or that already has `video_denoise`. There is no motion compensation, so a strong setting on a moving shot can
leave ghost trails. Verify's `noise` check builds the clip's picture with the function the render uses, so the two cannot differ (an
`nlmeans` piece is cut before the filter, since it works on one frame). It measures grain (the mean deviation of the
flattest fifth of 8x8 blocks) and edges (the mean of the steepest 2% of steps between 4x4 block means, down and
across) at the clip's middle frame, on a 480x270 centre crop taken after the filter, with and without it. It warns when
more than 90% of the grain stays, when less than 80% of the edges stay, or when the source has no grain to remove. A
fitted picture below 16x16 is counted as too small to measure, the check says how many clips it measured, and the render goes on.

### Sound effects

`audio_eq`, `hum` and `denoise` work on the clip's sound, on a video clip (its linked sound) or an audio clip, and are
refused on a clip that plays none. They are applied to the source's samples from the start of the file, in the order
`audio_eq` bands, `hum`, `denoise`, fades, then `volume`, before the clip is cut to its range. A piece that a `range.cut`
leaves therefore has the sound of the whole clip, with no start-up transient. `strength` 1 asks `afftdn` for 40 dB
of reduction. `afftdn` removes only noise at about its `floor` level, so set `floor` to the measured noise level
(`dalcy measure` on a quiet part); the default of -50 dB leaves louder noise alone. The filter delays the sound by 25 ms; dalcy pads the end and cuts the delay off.

`denoise: {method: nlm}` uses `anlmdn`, which has no noise level, so `floor` is refused with it. It only acts above a
strength of 1, so dalcy sets it to `10^(4 * strength)`: 0.01 to 1 gives about 1.1 to 10,000. On steady white noise it
removed about 6 dB at most, and it takes about 4 times as long as `afftdn`. It delays the sound by 8 ms (patch plus research), which
dalcy pads and cuts off the same way.

`hum: {freq: 60}` puts a two-pole `bandreject` notch (Q `width`, default 30) at `freq` and at each of the first
`harmonics` multiples, 4 by default. `freq` is 50 or 60 only; any other tone is removed with `audio_eq`. The notches keep the sample
count and add no delay. They are fixed, so hum that drifts is not followed, and a notch also takes a little of any real
sound near it (a low voice has energy at 120 Hz; a lower `width` takes more of it).
Equalizing before the volume (and not after it, as a first reading of the task list had it) is what lets a keyed
volume, which is applied after the cut, leave a cut piece the sound of the whole clip.

`compress: {threshold, ratio, attack, release, makeup}` evens out the level with `acompressor`. It is an effect of a clip
with sound and a field of a track. `threshold` is -60 to 0 dB, `ratio` 1.1 to 20, `attack` 1 to 2000 ms (default 20),
`release` 10 to 9000 ms (default 250) and `makeup` 0 to 36 dB (default 0). On a clip it runs after `denoise` and before
the fades and the volume, on the source's samples, so a cut piece or a chunk has the sound of the whole clip. On a track
it runs on the joined sound before `duck`; a `--range` or `--draft` window starts it cold, as it does `duck`, while
`--chunks` renders the sound in one pass and matches a single render. The filter keeps every sample in place, with no
delay. Its detector reads a steady tone about 3 dB over its RMS level, so the threshold is the level the filter sees; a
loud tone at -23 dBFS RMS with threshold -30 dB and ratio 4 came out at -29.9 dBFS. For an even voice at a set loudness
use `compress` with `output.loudness`.

### Ducking and loudness

`duck: {key: <track>, amount: <dB>}` on a track lowers that track's sound by about `amount` dB while the key track
plays sound, and lets it back over `release`. The key is another track that has no `duck` itself, and it stays in the
mix at its own level. dalcy turns the key into a steady full-level signal (`compand` passes anything above -45 dB as
0 dB), so that `sidechaincompress` at ratio 20 lowers the track by the same amount at any key level; the threshold
is set from `amount`, and the result was measured to within about 1 dB at 6, 12 and 20 dB. A window where the key or
the ducked track has no sound is not ducked. `sidechaincompress` ends as soon as either input ends and drops what it
has not paired yet, so both the key and the ducked track are padded with silence and the result is cut to the track's
length: the track plays out and recovers even when the key is shorter or its branch runs behind. The key is named by
the track name, which must be unique among tracks.

`output.loudness` (LUFS, -70 to -5) turns on two-pass loudness setting of a full render. The first pass plays the whole
mix through `loudnorm` in measuring mode to nowhere, with a graph and log of its own in a directory under `.dalcy/`
that is removed afterwards. It gives the integrated loudness and the true peak. The render then applies one constant
gain, `volume=<target - measured>dB`, to the mix: it can raise or lower the level, and it never changes the dynamics.
When the gain would take the true peak over -1.5 dBTP dalcy stops with exit 1 and the numbers, and renders
nothing: lower the target, tame the peaks in the edit, or set `output.limiter: true`. The limiter (`alimiter`, attack
5 ms, release 50 ms, run at four times the sample rate so that peaks between samples are limited too, with its
ceiling 2.5 dB under -1.5 dBTP, for the resampling's ripple and what the AAC encoder adds, which was up to 1.8 dB
on a full-scale 12 kHz tone) runs last, on
every render, with or without `loudness`; with it, the gain is not refused and `verify` shows how far the mix
is from the target after limiting. With `output.limiter`, `verify` also has a `true_peak` check that fails when the
rendered file passes -1.5 dBTP. The graph holds the gain. `graph` runs
the first pass too. A draft or a `--range` is not set. A mix with no sound is left as it is. `verify` gets a
`loudness` check that fails when the file is more than 1 LU from the target, and warns only when the meter has nothing
to measure (-70 LUFS).

### Filter constraints

| ffmpeg behaviour | Compiler rule |
|---|---|
| `maskedmerge` with a gray matte on YUV mixes colour wrongly | Convert both inputs and the matte to `gbrp` first |
| `blend` modes on YUV give wrong colours | Convert to `gbrp` first |
| `maskedmerge` on YUV reads a gray matte's chroma planes as they are | Build the matte in the picture's own format with `mergeplanes`, chroma at half size ([masks](#masks)) |
| `gblur` animated through `sigma` alone keeps the vertical blur | Animate `sigma` and `sigmaV` together |
| `pad` after an animated `scale` stops the render | Never `pad` after animated scaling; place the frame with `overlay` |
| `scale`, `eq`, `volume` evaluate once by default | Always set `eval=frame` when a value is animated |
| `amix` divides by the input count | Always `normalize=0` |
| Mono sources upmix 3 dB quieter per side | `aformat=channel_layouts=stereo` in every clip chain, level checked in tests |
| FFmpeg 9.1 graph-file argument | Pass the graph with `-/filter_complex <file>` |
| `find_rect` can report incorrect positions | Not used for tracking |

Test each compiler rule with a short render and check pixel values or audio levels.

### Size limits

A render runs one FFmpeg process for the whole timeline. At 1920×1080 it takes about 0.8 GB, plus 40 MB per clip
and 200 MB per video track above the first, so `check` warns above about 3 GB: more than 50 clips, counting each
upper video track as 5. The video encoder is limited to 8 threads, because x264 otherwise starts more on machines
with more cores and each holds frames. [Chunked rendering](#chunked-rendering) renders a long project in parts.

### Chunked rendering

`dalcy render --chunks N [--jobs J]` renders the picture in N windows of near-equal length and the sound of the whole
timeline in one pass, then joins them with `ffmpeg -f concat -c copy`, so the picture is not encoded again. Each window
is the picture a `--range` render of the same frames gives, encoded with the project's settings into an MPEG-TS file
(its 90 kHz time base holds 24, 25 and 30000/1001 fps exactly; Matroska's millisecond base does not). The sound goes
through the same loudness, ducking and limiter steps as in a single pass. At most J parts run at once (default 1), each
costing the memory of a render of its window. Each part's encoder writes the colour tags of the part's first frame, and a join whose tags change makes FFmpeg
rebuild its filters and lose frames, so a part whose tags differ from part-0's is rendered again with part-0's tags
(`setparams` at the end of its graph): the tags of a single pass. The output file is the same as for a single pass, and so are the `verify`
report and contact sheet that `--report` writes. With `--report`, `render.sh` still repeats the render in one pass.

The result has the frame count, duration and sound of a single pass. With a lossless encode (`crf: 0`) every picture
frame is equal too; at another CRF the encoder makes other choices at each window's start, so the bytes differ and the
pictures stay close.

`--chunks` refuses `av1` and `vp9`, whose frames MPEG-TS cannot carry (ffprobe reads them as unknown data). H.265
parts join into an MP4 with `-tag:v hvc1`. `--chunks` also refuses a project with ops, whose
joined parts are untested. It cannot be used with `--range` or `--draft`, and it refuses a count that gives a
part of less than 2 seconds of picture, because FFmpeg's concat reader estimates the length of a part from its
packets and compresses the time of one of a few frames. The join is written beside the output and replaces it only after dalcy checks the picture's packet count
and duration (to within one frame) against the sum of the parts; when they differ it stops with exit 2, naming the
parts, and leaves the earlier output. The check does not compare each frame's time: the join can differ from the
nominal frame grid by a few ticks of the 90 kHz clock.

Each part is written under `.dalcy/chunks/` as a temporary file and renamed when ffmpeg finishes, and its name is a
hash of the project, the size, modification time, change time and inode of every file it reads, its filter graph and its arguments. A run that stops
leaves the finished parts, and the next run with the same project renders only the others. A successful run removes
the parts. The name also holds the FFmpeg version, and a lock file `.dalcy/chunks.lock`, created only if it does not exist and holding the process ID, refuses a
second chunked render in the same work directory. A run that ends without removing it leaves it, and the refusal
names the file and the process so that it can be deleted once that process is gone. Systems other than Linux and macOS do not give the change time and inode, so a run there renders every part.

## 6. How the AI sees and checks results

### Eyes

- `dalcy still --at T` traces the final frame back through its predecessor stages and renders it. `--without <id>` renders
  the same frame with that clip's effects removed, for before/after. From task 7 it can also skip one named
  layer. Stills and ranges resolve layer times against the full project before selecting frames.
- `dalcy sheet` renders a grid of stills, by default one every second up to 48, each labelled with its timeline
  time and the clip id under it. An agent finds a wrong cut or an empty frame here without watching the video.
  `dalcy sheet <file>` shows the frame on screen at each time of a raw file.
- `dalcy render --range A-B --draft` renders a few seconds at 480p with `-preset ultrafast`, for checking motion
  and sound.
- `dalcy scope --at T` writes two images of one frame for color work: a waveform (brightness from left to right) and
  a vectorscope (which colors, and how strong).
- `dalcy sound --range A-B` writes two images of a span of sound: a waveform with one band per channel and a
  spectrum from 0 Hz to `--top`, which it resamples to twice `--top` because `showspectrumpic` draws `start` and
  `stop` at the wrong frequencies. It prints each channel's peak and RMS over the span in dBFS and says "not
  measured" for a silent span. Picture sizes are constants, the span is 0.5 to 120 seconds, and it ends by
  3600 seconds. The timeline's mix is the sound before `output.loudness` and `output.limiter`. No check reads the
  pictures, because an EQ result has no exact expected level to compare. The command refuses to replace a picture
  without `--force`.

### Raw footage

Four commands read one raw file and print JSON, before any project exists:

- `dalcy scenes <file> [--threshold N]` lists the cuts `scdet` finds, each with its time and score (default 10).
- `dalcy silence <file> [--noise DB] [--min SECONDS]` lists the silent ranges `silencedetect` finds (defaults -40 dB
  and 0.5 s). A silence that lasts to the end of the file ends at the file's sound length.
- `dalcy transcribe <file> [--model FILE] [--language CODE]` lists the words with start and end times in seconds. It
  runs ffmpeg's `whisper` filter on the CPU with `max_len=1`, the model named by `--model` or `DALCY_WHISPER_MODEL`
  and the language `--language` names (a two or three letter code, `en` by default). `auto` is refused, because whisper
  then guesses per chunk and can write another language. A model whose GGML header gives 51864 words (the English-only size; the multilingual models have 51865 or more) reads
  English only, whatever the file is called, and `transcribe` stops with exit 1 when it is given another language. Use `ggml-base.en.bin` for English and
  `ggml-small.bin` for Japanese.
  Transcription needs an ffmpeg built with `--enable-whisper`, which the pinned CI archive lacks and some local builds lack; without the filter
  `transcribe` fails and names the missing build. The filter gives some words the same start and end; they are kept as given. The words are kept in
  `.dalcy/transcripts/`, keyed by the file, the model and the language, so a second run costs nothing. In Japanese the filter
returns whole sentences, not words, and each entry of the transcript is one sentence.

- `dalcy detect <file> --from T --to T [--every SECONDS] [--min SECONDS] --model MODEL.xml [--matte-out analysis/FILE.mkv] [--matte-every SECONDS] [--matte-track-peak SCORE] [--matte-track-support SCORE]` samples frames and runs a
  local OpenVINO model. `--from` and `--to` use seconds from the start of the video stream. The default
  `--classes person:0` selects the person class; `--classes person:0,car:2` selects
  more than one class. Class names are labels for the supplied model's numeric class ids. The `coco6` format expects
  fixed NCHW RGB input scaled to 0–1 and output rows `[x1,y1,x2,y2,confidence,class_id]` in model-input pixels. The
  `ssd7` format expects fixed NCHW BGR input in 0–255 and output rows
  `[image_id,class_id,confidence,x1,y1,x2,y2]` with normalized boxes. The model can be replaced by another OpenVINO IR
  that follows one of these contracts. Set `DALCY_OPENVINO_PYTHON` when OpenVINO, NumPy and OpenCV are installed in a
  Python environment other than `python3`.
  A whole frame shrunk to a small model input leaves a distant face only a few pixels wide, and the model misses it.
  For an `ssd7` model whose input can be resized, Dalcy also runs the model at an input up to 1024 pixels wide in the
  frame's own shape, and keeps from that pass only boxes up to 64 input pixels on a side. The model's own input finds
  the larger objects; a large box from the enlarged pass is usually false. Where both passes find the same object, the
  box with the higher confidence is kept. A model with a fixed input runs at its own size only.
  A compatible example is the `detr-resnet-50` export in Intel's
  [crowd-detection repository](https://huggingface.co/Intel/crowd-detection), using the
  [Apache-2.0 DETR weights](https://huggingface.co/facebook/detr-resnet-50). The same repository's YOLO26 variants
  use AGPL-3.0. Check each model's own license before using it. The model runs locally and Dalcy does not upload frames.
  Its `export_and_quantize.sh detr-resnet-50 FP16` command writes
  `detr-resnet-50_openvino_model/detr-resnet-50.xml`; the first export downloads the model and Python packages.
  The command reports decoded frame presentation timestamps, class labels, confidence, normalized boxes and heuristic
  box tracks. Track IDs associate class-matched boxes by overlap and center distance; they do not identify a person.
  With `--matte-out`, Dalcy writes a grayscale FFV1 matte under `analysis/`. The matte expands each box by 25 percent
  by default, and `--matte-padding` changes that fraction from 0 to 1. It interpolates only between adjacent observed
  samples of the same track. A missing sample or a longer gap leaves that part black and is listed in `matte_coverage`.
  With or without a matte, the last sample is the last frame before `--to`. The detector does not look at the frame at
  `--to`, so a range may end where the next shot starts, or at the end of the video. The matte's frames
  after the last sample hold its boxes. When `--from` lies between two source frames, the first sample's boxes start the
  matte. When a source has no frame shortly before `--to`, the frame at `--to` is used. `matte_source` is the start of the range,
  written for the `source` of a clip's own [matte](#matte-files).
  With `--matte-every`, shorter than `--every`, Dalcy decodes the range once and reads a frame that often for the
  matte, at most 3000 frames with the last frame of the range counted; a longer range is read less often. A subject
  that moves between two `--every` samples, or that the detector misses on one of them, then stays covered. The tracks
  follow these frames and continue across up to five missed frames in a row, within the two-second cap. When a track
  ends and another starts within 1.05 seconds near the same place and at a like size, the box moves from the one to the
  other. A box never moves across a cut that FFmpeg's `scdet` finds. The last box before the cut and the first one after it
  are held up to the cut when they are within the gap of five missed frames. The first and the last box of the range are
  held to its ends in the same way. `uncertain_ranges` names the time held across missed frames. The matte frame on
  each side of the cut holds the boxes of both shots, as a render can show the cut one frame earlier or later.
  `uncovered_ranges` still names a frame that only a box of the other shot lies on. Two tracks
  do not join when a frame near the gap shows them apart, as two people. The track seen last takes a box first, and never
  one more than twice or less than half the size of its last box. By default the matte draws every box at or above `--confidence`, so weak boxes on water, hands and
  foliage are drawn too. Two options leave such boxes out, and with either of them a short or weak detection of a real
  face can stay uncovered.
  `--matte-track-peak 0.8` draws a track only when one of its boxes reaches 0.8. `--matte-track-support 0.5` draws a box
  only within half a second of a box of the same track that reaches 0.5. A weak stretch shorter than the bridged gap is
  drawn all the same. One of up to 1.05 seconds between two drawn stretches of a track is joined as two tracks are, so a
  face that stays in place stays covered. With both options, a track with three boxes of 0.5 is drawn without reaching
  0.8. Leave an option out, or pass 0, to turn it off. The report still lists only the `--every` samples, with every box
  at or above `--confidence`, and the tracks those samples show; `matte_coverage.sampling` gives the spacing, the frame
  count and the rules in use.
  The matte file writes a box only when it moves, so many still tracks over a long range stay within the limit of
  200000 box updates.
  For a variable-frame-rate source, Dalcy writes the matte on a constant-rate grid at the source's nominal frame rate.
  It places detections by decoded presentation timestamps relative to the first source frame, and the renderer resamples
  the matte by time. The JSON report names the rational matte rate, requested duration and raster duration; Dalcy refuses
  matte generation when ffprobe gives no nominal frame rate. This conversion does not make sparse detector samples cover
  unsampled motion.
  The matte draws rectangles, not face segmentation, and cannot prove a face is fully covered. The command reports the decoded frame presentation timestamps, class labels, confidence and normalized boxes. It
  suggests an empty range only across consecutive samples with no selected class. The maximum is 300 samples. Sparse
  sampling and model misses can hide objects between samples, so the range is a review suggestion, not proof of
  absence. The command does not change the project or media. Inspect suggested ranges with `dalcy sheet <file>` or
  `dalcy still --at T` before creating edit operations.

`dalcy captions [--model FILE] [--language CODE] [-o FILE]` writes an SRT (default `captions.srt` beside the project) from the
transcripts of the media the timeline plays. Each word moves to program time through the clip's in point and its
position, and through the project's `range.cut` ops, so a word in a cut is dropped; sound notes such as `[MUSIC]` are
dropped too. A word is moved by both its start and its end, so a word that a cut splits keeps only its surviving part, and a
caption never runs past its clip, the next cut or the picture. A line breaks at a pause of 0.6 s, at 42 characters, or
at 5 s. In Japanese, Chinese and Cantonese (`ja`, `zh`, `yue`) the entries are joined with no space, a line holds at
most 20 characters and ends after a `。`, and a sentence longer than 20 characters is cut into even parts, each cut moved
up to four characters to a nearby `、` or `。`. The parts share the sentence's time by their share of its characters.
Against the sound of the Japanese example, the whisper sentence starts were 0.2 to 1.8 s from the speech, and the two
cuts at a `、` that could be checked were within 0.2 s of the pause. The language is `--language`, else the project's
`captions.language`, else `en`. Run it again after the edit changes. The default output is the project's `captions.file`, else `captions.srt`;
`captions` takes no `--plan`. A sentence is cut in file time, before the clip and the ops are applied, so a cut removes
only the lines it covers.

`dalcy captions import <file.srt|file.vtt> [-o FILE]` reads a caption file made elsewhere and writes it as the SRT the
project burns in (the project's `captions.file`, else `captions.srt`). The destination must be an `.srt` file inside the
project directory, and import will not replace the project file, the imported file or a media file. It prints the file, the cue count and the first and
last times. It refuses, with the cue number and the line of the source file, and writes nothing, when a cue ends at or
before its start, starts before the previous cue ends, or ends after the end of the program (the picture length after
the ops). It also refuses any markup other than `<i>`, `<b>` and `<u>` (so `<v>`, `<c>`, `<font>`, timestamps, `{\an8}`
overrides, WebVTT cue settings, `STYLE` and `REGION` blocks), a `&` in WebVTT text (SubRip has no character
references), any character that is not printable (NUL, other controls, format characters such as a byte order mark or
bidi marks, unassigned characters; a no-break space, tab and newline are allowed) and invalid UTF-8. Times are
`HH:MM:SS,mmm` in SubRip and `[HH:]MM:SS.mmm` in WebVTT, with two-digit hours, minutes and seconds up to 59, and
three-digit milliseconds. `check` applies the same rules to a `captions.file` that ends in `.srt` or `.vtt`.

The project field `captions: {file, size, color, margin, language, font}` burns that file into the picture with the `subtitles`
filter at render, still and sheet time. `size` and `margin` are pixels of the output picture, `color` is `#RRGGBB`,
`white` or `black`, `language` is the spoken language (`en` by default) and `font` is a font family of letters, digits, spaces and `- . _ /` only. For `ja`, `zh`, `yue`
and `ko`, `check` looks for an installed font with those glyphs through `fc-list` and fails on `captions.language` when
there is none (`dalcy captions` and `dalcy captions import` write the SRT without one) (the `fonts-noto-cjk` package has
one); the burn-in then names that family, or `font` when it is set and has those glyphs. A `font` without them is an
error, so no caption is drawn as boxes. Without a `language` that needs a font, `font` is used as given. A missing file is a warning on `check`, so that `captions` can make it.

An agent finds the pauses of an interview with `silence`, or from the gaps between words, then cuts them with `edit plan`.

### Numbers

`dalcy measure` runs one ffmpeg pass with `ebur128`, `silencedetect`, `blackdetect`, `scdet` and `signalstats`
and writes JSON. Four `signalstats` take every fourth frame each, because one would take most of the time:

```json
{"duration_s": 9.5, "frames": 228, "size": "1920x1080", "fps": 24, "video_codec": "h264",
 "audio_codec": "aac", "sample_rate": 48000, "audio_duration_s": 9.5,
 "loudness": {"integrated_lufs": -16.1, "true_peak_db": -1.6},
 "silence": [{"from": 8.9, "to": 9.5}], "black": [],
 "cuts": [3.0, 5.5], "luma_per_s": [41.2, 88.0, 90.1]}
```

### Verify

`dalcy verify` compares the render with what the timeline says it should be:

| Check | Fails when |
|---|---|
| Length | video differs from its composed picture length by more than 1 frame, or audio differs from its resolved mix length by more than 1 frame plus 21 ms (one AAC frame) |
| Frame count | decoded video frame count differs from the exclusive end frame of the composed picture |
| Size, rate, codecs | they differ from `output`; ffprobe names the H.265 codec `hevc`, which the check accepts for `h265` |
| Container | the file's container is not the one its extension names (`.mp4`, `.mov`, `.mkv`, `.webm`); another extension passes |
| Profile | for `prores`, `dnxhr` and `ffv1`, ffprobe's pixel format, profile name or (in a `.mov` file) video tag differs from the profile's; a probe with no pixel format reports "not measured" |
| Codec tag | an H.265 MP4 does not carry the `hvc1` tag that QuickTime and Safari need (warning) |
| Black | a black range of 0.5 s or more lies where a media clip, or an image on the first track, is visible (warning) |
| Silence | a silent range of 0.5 s or more lies where the clip's source, at the same time, peaks at -30 dB or louder (warning) |
| Cuts | no cut is detected within 1 frame of an uncovered hard cut between two different media files on the first track (warning) |
| Key coverage | a keyed clip (`chroma_key` or `luma_key`) clears less than 2% or more than 98% of its picture at its first, middle or last frame (warning). The share is measured on the clip's source frames through the filters of the render. |
| Hum | a clip with `hum` has a stretch of 1 s or more, outside its fades, not retimed, with no other clip's sound (stretches are what is left of the clip after every overlap) and starting after the notch has settled (twice `width`/(pi * `freq`) seconds into the source file), where the source's loudest notch band (Q 10) falls less than 10 dB in the render, or where the source has no hum (under -70 dB in every notch band), which means `freq` is wrong (warning). The clip's own `volume` is taken out of the fall. Without such a stretch the check passes and says so. Only projects with `hum` have this check. |
| Grade effect | a `balance` or `vignette` on a media clip does not move the clip's middle frame: the corners do not fall by at least 2% of their share of the centre, or a colour of the zone moves the wrong way or by under 0.5 of 255 (warning). The effect is compared with the same frame without it, in the pixels of the zone. |
| Window motion | a clip's keyed mask or `shape_mask` window has a compiled matte whose position (the middle of its box) or size, at the first, middle or last shown frame of the clip, is off the window its keys give by more than the raster step, or its keys all have one value (warning). Size is judged only where the window is at least 8 px on both sides; a thinner one reports "size not measured: window too thin", and a feathered ellipse "size not measured: feathered ellipse", and only their position is judged. The matte is drawn from the expression the render uses, not read from the footage. |
| Matte | the matte of a clip's `mask` or `shape_mask` file, read at its own size through the render's `matteSource`, is black in every frame of the clip the program shows (warning). Where the light falls is not judged. |
| Sharpness | a `blur` does not lower, or a `sharpen` does not raise, the sharpness of the shown clip frame where the effect is strongest, or that frame has no detail (warning). Sharpness is the mean difference between neighbouring pixels of the frame fitted to the output size at its own aspect ratio, without padding. The effect goes through `compile.GradeFrame`, the graph the render uses, mask included. An unmasked effect must move it by 2% or more; a masked one only in the right direction. An effect with no shown frame, or a picture under 16x16 px, is reported as not measured (warning). Only clips of a video file are measured, and only the effect itself, not the render. |
| Compress | a clip with the `compress` effect (a track's `compress` is not checked) that plays alone for 1 s or more has a spread of 100 ms RMS levels (95th minus 10th percentile) that is less than 1 dB under the source's over the same span (warning). Only blocks where the source is above -50 dB are measured, in both files. A source with none passes as not measured, and a span where the render is silent is left out. Spans under other sound, retimed clips, keyed volumes, ducked tracks, fades and programs with cuts are not measured. |
| Loudness | `output.loudness` is set and the result is more than 1 LU away, or true peak is above -1 dB |

A full `render` always runs the checks and exits 3 when one fails. With `--report` it also writes `out.verify.json`
and `out.sheet.png`, the sheet showing frames of the rendered file, and `.dalcy/render.sh`. `--report` cannot be
used with `--range` or `--draft`. Renders with `--range` or `--draft` are not verified. The agent's
instructions (`dalcy guide`) require it to inspect both artifacts. A render can pass every numeric check and still show the wrong shot.

### Test footage for dalcy itself

The repository's tests generate their clips when they run: pictures that are a barcode, a row of 16 black or
white blocks drawn with `geq` from a 4-bit clip number and a 12-bit frame number, and a tone per clip.
A test renders a project, reads the blocks back from each output frame, and knows exactly which source frame
landed at each timeline frame. That catches off-by-one trims, wrong transition offsets and wrong speed. Tones
of different pitch per clip let tests find each clip's sound in the mix.

## 7. AI pieces outside ffmpeg

| Need | First version | Later |
|---|---|---|
| Deciding the edit | the driving agent | optional embedded agent (`dalcy ask`) |
| Words with times | none | `dalcy transcribe` runs whisper.cpp, writes JSON; the agent cuts by words |
| Scene cuts, silence | `scdet`, `silencedetect` (task 8) | |
| Captions | `subtitles` filter from an SRT | SRT made from transcripts |
| Tracking | none | external tracker writes per-frame positions to JSON; a parameter takes `keys: file.json` |
| AI masks | none | external segmentation writes a matte video; an effect takes `matte: file.mp4` |
| Voice isolation, AI denoise | `afftdn` only | external model writes a cleaned audio file |

Every outside piece hands dalcy a file (JSON keys, a matte video, an audio file). dalcy never links a model library.

## 8. Out of scope

- A GUI, a live preview, or playback inside dalcy.
- 3D, particles, node-based compositing.
- Rotoscoping by hand.
- Import from or export to Resolve or Premiere, and import from OpenTimelineIO.
- Smooth optical-flow slow motion beyond `minterpolate`.
- Color management beyond `zscale`/`colorspace` (no ACES or OpenColorIO).
- Rendering on more than one machine.

## 9. Code layout

Dalcy builds one Go binary from the module `github.com/dalcyhq/dalcy`. FFmpeg runs as a separate process.
External tools exchange files with the editor as described in section 7.

| Package | Job |
|---|---|
| `cmd/dalcy` | Parse the command line, print text or JSON |
| `internal/project` | Load and validate YAML, resolve times to frames, place clips |
| `internal/compile` | Build the filter graph and ffmpeg arguments from a resolved project |
| `internal/fx` | Effect catalog and keyframe-to-formula conversion |
| `internal/ffmpeg` | Find and version-check `ffmpeg`/`ffprobe`, run them, read progress, probe files |
| `internal/inspect` | Stills, sheets, measure, verify |

Dependencies: `github.com/goccy/go-yaml` (strict decoding that reports line and column), the standard library
for the rest, including the command line. dalcy finds ffmpeg on `PATH` or through `DALCY_FFMPEG`, and refuses a
version older than its supported FFmpeg release.

FFmpeg can spin in one of its own threads, for example after a failed allocation, and then ignore a single SIGTERM.
dalcy therefore starts every `ffmpeg` and `ffprobe` through `internal/ffmpeg`, which kills one that makes no progress
for `DALCY_STALL_TIMEOUT` (10 minutes by default). Progress is output dalcy receives, a change in the `-progress`
frame, time or size, or, on Linux, bytes read. Every `ffmpeg` run whose stdout carries no data is asked for those
`-progress` lines, because a small input is read long before the run ends. On Linux the kernel also kills the process when dalcy dies.

## 10. First-version configuration

| Area | Design |
|---|---|
| Agent | An external agent operates the CLI. Dalcy requires no model API key or embedded prompt code. |
| Project and commands | Strict YAML stores the project and its comments. The agent sends typed JSON operations and reads JSON results. |
| Time | Accept seconds and project frames with explicit units, such as `2.5s` and `60f`. |
| Runtime | Target FFmpeg and ffprobe 9.1. `.github/workflows/ci.yml` pins the CI archive by URL and SHA-256. |
| Transcription | Invoke a separately installed whisper.cpp and local model. Preserve the actual timed transcript for replay. |
| Raw clip filters | Allow raw FFmpeg text with a warning from `check`. Treat the effect as unknown in `verify`. Picture layers use their own allowlist. |
| Test media | Tests generate their clips when they run. The attributed *Tears of Steel* demo shots are cut into a directory git ignores. |

## 11. Tasks

Each task ends with something the owner can watch or run. A task is done when its result exists and its tests
pass in CI.

1. **Three-cut edit.** `internal/project` (load, times, placement for one video track), `internal/compile`
   (per-clip chains decoded from the start, `concat`, linked sound, output encode), `internal/ffmpeg` (find,
   version check, run), commands `probe`, `check`, `render`. `render` writes the MP4 plus `.dalcy/graph.txt`, and
   with `--report` also `.dalcy/render.sh`; it does not verify or write a sheet yet. Tests: barcode clips at 25 fps rendered to 24 fps
   must show the expected source frame at every output frame, and each clip's tone must sit under its own
   frames. `examples/tos/edit.dalcy.yaml` names its three source files (`ship.mp4`, `celia.mp4`, `thom.mp4`,
   cut from Tears of Steel, © Blender Foundation, CC BY 3.0), their cut ranges (0.5–3.5 s, 1–4 s, 2–5 s) and the
   attribution. The clips stay outside git. CI downloads one static FFmpeg 9.1 archive containing both
   `ffmpeg` and `ffprobe`. Record its URL and SHA-256 in the repository. *Owner sees:* the three-shot cut with
   sound at `examples/tos/out.mp4`, and its `render.sh` when rendered with `--report`.
2. **Eyes.** `still`, `sheet`, `graph`, `--range`, `--draft`. *Owner sees:* a labelled contact sheet of the task 1 edit,
   and a 3 s draft render with the time it took.
3. **Checks.** `measure`, `verify`, `render --report` with `out.verify.json`, the agent instructions printed by `dalcy guide`. *Owner sees:* a
   deliberately truncated copy of the task 1 output (`ffmpeg -t 8 -c copy`) failing `verify` on length and frame
   count with exit code 3, and the message it gives.
4. **More tracks.** Upper video tracks, audio tracks, gaps, image and color clips, `amix`. *Owner sees:* the edit
   with a logo in the corner and music under it.
5. **Transitions.** `xfade`, `acrossfade`, offsets, frame-exact tests. *Owner sees:* the same edit with
   dissolves and a wipe.
6. **Keyframes.** Formula builder, `sendcmd` path, `transform`, `opacity`, `volume` keys, `fade_in/out`.
   *Owner sees:* a title that slides in and fades out, music that fades at the end.
7. **Color and titles.** `color`, `curves`, `lut`, text clips, `scope`. *Owner sees:* a graded version beside
   the ungraded one in one sheet. Ship the [ordered evaluator and range cut](layering.md#evaluation-rules)
   through plan, still/range/full render, apply, reload, delivery and replay. On a 40s shot at 24 fps, apply
   a grayscale layer over [28s,34s) and cut [30s,32s). Reverse the two operations in a second project.
   Both outputs must contain 912 frames with identical source identities. Require 96 versus 144 graded frames,
   and different pixels exactly on [768,816). Test batch boundaries and the [other edit cases](layering.md#acceptance-tests).
   Insert X inside A, then move the generated right piece by ID. Require identical IDs, source frames and
   placements in one batch, across save/reload and on replay. Compare a rectangle across clips, transition arms and upper titles, its inside/outside pixels and linked sound.
   Check a pinned split at 10f/16f/22f, layer input changes at unchanged bounds, and missing IDs assigned without
   changing rendered frames. Compare drafts to identically downscaled controls with rectangle edges inside draft
   pixels. Check empty coverage after deletion, video bounds with audio tails, isolated artifacts, stale and
   retried applies, and an invalid intermediate step leaving the live project intact. Deliver the cut
   and [replay it](#recording-and-replaying-a-delivery) from a clean directory with relocated originals and
   a relocated font used in the graph. Require equal portable graphs and decoded frames. Select the first
   of two different full renders of one plan and require its receipt’s bytes in the delivery. Change those
   bytes before copying and require a digest error with no published directory.
   Compare each revision, decoded video/audio/timing and file bytes. Test a changed input, missing font,
   unavailable tool build, saved model output with the model offline, and a retry after an interrupted apply.
8. **Footage understanding.** `scenes`, `silence`, `transcribe` (whisper.cpp), `captions`. *Owner sees:* an
   agent-made cut of an interview clip that removes the pauses, with burned-in captions.
9. **Project setup.** Add `init` with stable clip IDs. *Owner sees:* the task 1 cut rebuilt by the agent from
   the starter project and an operation list. When speed changes arrive after task 10, test inherited layer
   coverage and source identities using the [sample map](layering.md#edits-to-the-whole-program).
10. **Audio finishing.** `audio_eq`, `denoise`, `duck`, two-pass loudness. *Owner sees:* the edit with music
    that dips under speech and a measured -16 LUFS.

After task 10, in order of expected use: qualifiers, speed
ramps, stabilizing, input seeking for long sources (checked frame by frame against decoding from the start),
chunked rendering for long timelines, `dalcy ask` (if chosen), external
tracking and mattes.
