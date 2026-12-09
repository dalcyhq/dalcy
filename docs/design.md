# dalcy design

Status: proposal, 2026-12-09. No product code exists yet.

The owner wants agents to operate Dalcy and the edit to be repeatable while the original materials exist.
The agent plans and previews an edit before applying it. Each delivered cut should also carry a replay
bundle. The original footage supplies the pictures and sound. The bundle supplies the choices, generated
assets, tool identities and expected hashes that the footage cannot supply.

## Summary

dalcy is a command-line video editor written in Go. The timeline lives in a YAML project file. `dalcy render`
compiles that file into one ffmpeg command, runs it, and then checks the output: it measures duration, frame count,
black frames, silence and loudness, and writes a contact sheet of stills. An AI agent runs the commands, reads
their JSON output, inspects the stills and presents the cut to the owner.

The first version calls no AI model itself. The agent that drives it (Claude Code or another) does the deciding;
dalcy gives it a timeline it can write as text, a renderer, and eyes. Speech-to-text comes in a later task through
whisper.cpp, run as a separate program.

The first task produces a real edited video: three shots of Tears of Steel cut together with their sound.

## 1. Evidence this design builds on

Two studies on this machine (2026-12-09) tested ffmpeg against DaVinci Resolve's basic editing. They are kept in
the coordinator's workspace (`hq/.tmp/report-ffmpeg-study.md`, `hq/.tmp/report-video-sheet.md`). Their results
that shape this design:

- ffmpeg 9.1 renders almost every basic cut, color, audio, compositing and export task: 58 synthetic tests and
  41 tests on real footage. 26 of the 41 work directly, 10 need extra code around ffmpeg, and 5 need another
  tool.
- ffmpeg has no timeline. Ripple delete, multi-track stacking, transition offsets and keyframes all have to be
  computed by the caller and written into a filter graph.
- Keyframes become formulas of time (`overlay=x='20+t*80'`, `volume=eval=frame:volume='if(lt(t,2),...)'`), or
  `sendcmd` commands for options that ffmpeg can change while running.
- Four filters exit 0 with a wrong picture: `maskedmerge` and `blend` on YUV frames, `gblur` animated through
  `sigma` alone, and `showspectrumpic` with `start`/`stop`. Two of the first study's own tests also exited 0 with
  wrong pictures, and only stills caught them. dalcy must look at its own renders.
- Cuts at 0.1 s on 25 fps footage rounded each cut to 3 frames. A 1000-cut render produced 120 s instead of 100 s.
  dalcy must snap every time to a frame.
- Tracking, AI masks, 3D, live preview and timeline exchange with Resolve or Premiere need other programs.
- `-filter_complex_script` is gone in 9.1. A graph file is passed with `-/filter_complex <file>`.

This design adds these measurements, made with ffmpeg 9.1, mostly on four 960x540, 24 fps Tears of Steel clips
(scripts in the coordinator's scratch space, not in this repository):

- **Inputs cost memory.** One `-ss`/`-t` input per clip, joined with `concat`: 40 clips peaked at 781 MB,
  160 clips at 2.1 GB (about 12 MB per input). One input per file with `split` and `trim`: 519 MB and 670 MB,
  but `split` holds decoded frames until every branch has read them, so its memory grows with the distance
  between the parts of a long source that the timeline uses.
- **Seeking by time drops frames.** 40 cuts of 12 frames each via `-ss`/`-t` gave 476 frames instead of 480.
  Selecting frames by number with `fps=24,trim=start_frame=N:end_frame=M` gave exactly 12 frames for every cut
  that lay inside its source. The only short cuts were the two that asked for frames past the end of a 61-frame
  clip.
- **Seeking moves the frame grid.** A review of this design found it, and I confirmed it with a barcode clip
  (each frame carries its own number): 25 fps source, 24 fps output, `in: 3.125s`, 12 frames. Decoding from the
  start with `fps=24,trim=start_frame=75:end_frame=87` picked source frames 78–90. Opening the input with
  `-ss 2.125` and trimming frames 24–36 picked 79–91, one frame late, with the same frame count.
- **The fixed chain on real footage.** Three cuts (ship 0.5–3.5 s, celia 1–4 s, thom 2–5 s), decoded from the
  start and scaled to 1920x1080, rendered 216 frames at 24 fps, 9.000 s, with AAC sound of 8.999 s. Stills at
  frames 0, 71, 72, 143, 144 and 215 show the three shots in order, changing at frames 72 and 144.

## 2. Who drives it

### An AI agent

The agent works in a loop:

1. Look at the raw footage: `dalcy probe` for size, rate and length, `dalcy sheet` for a grid of stills,
   `dalcy scenes` and `dalcy silence` for cut points, later `dalcy transcribe` for words with times.
2. Create a declarative project from the request. From task 7, change an existing edit through the
   [agent editing interface](layering.md#how-an-agent-makes-the-edit).
3. `dalcy check`: fix every reported problem. Each problem names its place in the file
   (`tracks[0].clips[2].out`) and the line number.
4. `dalcy still --at 12.5s` or `dalcy render --range 10s-15s --draft` to look at one spot cheaply.
5. `dalcy render`: full render plus checks. Read `out.verify.json` and open `out.sheet.png`.
6. Revise a candidate that misses the request. From task 7, apply the inspected candidate. Show the owner the render.

With `--json`, success returns one object on stdout. Failure returns one object containing a diagnostics array
on stderr and a nonzero exit code. Media commands return paths to their artifacts. The agent opens PNGs with
its image reader. The owner can compare two previews when a creative choice needs clarification.

### What dalcy does not do in the first version

dalcy does not call an LLM, does not run a server, and has no GUI or live preview. Owner choice 1 covers a
later `dalcy ask` command that would call the Claude API.

## 3. Project file

The proposed `layers` field applies ordered effects to the completed picture. A layer can follow clip edges,
stay at fixed program times, or cover every video frame. Clip-local `effects` still correct a shot before its
transition. The format, edit rules, alternatives and owner choices are in [Layered effects through timeline
edits](layering.md).

### Sample

```yaml
dalcy: 1                       # file format version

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
- **Transitions.** `transition` on a clip blends it with the previous clip on the same track over `length`. The
  clip starts `length` earlier, so the track gets `length` shorter; later unpinned clips move earlier too. This is
  what ffmpeg's `xfade` and `acrossfade` do. The previous clip must be at least `length` long.
- **Keyframes.** Any parameter marked "animatable" in the effect catalog takes either a value or a list of
  `{at, value, ease}`. `at` is time from the clip's start, so moving a clip moves its animation. `ease` is
  `linear` (default), `in`, `out`, `in_out` or `hold`, and shapes the move toward the next key. Before the first
  key the value is the first key's value; after the last key it is the last key's value.
- **Fitting.** A source whose size differs from `output.size` is scaled to fit inside it and centred, with black
  bars on the first track and transparent bars on later tracks. `fit: cover` fills the frame and crops instead;
  `fit: stretch` ignores the aspect ratio.
- **IDs.** An existing clip without an ID can render. New clips created by commands have unique IDs. Mutations
  and layer anchors target IDs. A diagnostic can locate an unnamed clip by its path. The
  [agent editing interface](layering.md#identify-the-requested-picture) defines how an agent assigns missing IDs.
- **Strictness.** An unknown field is an error, so a misspelled `ease: inout` or `trnasition:` stops `check`
  instead of being ignored.

### Clip kinds

| Kind | Fields | ffmpeg source |
|---|---|---|
| Media clip | `media`, `in`, `out` | the file, one input per clip |
| Image clip | `media` (PNG/JPEG), `length` | the file with `-loop 1` |
| Text clip | `text`, `length`, `style` | `drawtext` on a transparent `color` source |
| Color clip | `color: "#202020"`, `length` | `color` source |
| Silence / gap | omit the clip and pin the next one with `at` | `color` black or transparent, `anullsrc` |

## 4. Commands

| Command | Job | Output | Task |
|---|---|---|---|
| `dalcy probe <file>...` | Size, frame rate, length, sound channels of each file (`ffprobe`) | text / JSON | 1 |
| `dalcy check` | Load and validate the project, print every problem with path and line | text / JSON, exit 1 on errors | 1 |
| `dalcy render` | Compile, run ffmpeg, save the graph and command; from task 3 also run `verify` and write a sheet | `out.mp4`; later `out.verify.json`, `out.sheet.png` | 1; checks in 3 |
| `dalcy graph` | Print the ffmpeg command and filter graph without running it | text | 2 |
| `dalcy render --range A-B --draft` | Render only part of the timeline, at 480p with a fast preset | file | 2 |
| `dalcy still --at T` | One frame; `--without <id>` bypasses a clip’s effects or a single layer | PNG | 2; layers in 7 |
| `dalcy sheet` | Grid of stills of the timeline or a file, each labelled with its time | PNG | 2 |
| `dalcy measure <file>` | Loudness, true peak, silence, black frames, cuts, brightness per second | JSON | 3 |
| `dalcy verify <file>` | Compare a render with the timeline: pass or fail per check | JSON, exit 3 on failure | 3 |
| `dalcy scenes <file>` | Cut points in raw footage (`scdet`) | JSON | 8 |
| `dalcy silence <file>` | Silent ranges in raw footage (`silencedetect`) | JSON | 8 |
| `dalcy transcribe <file>` | Words with start and end times (whisper.cpp) | JSON | 8 |
| `dalcy captions` | SRT from the transcripts of the clips on the timeline | SRT | 8 |
| `dalcy edit plan --base REV --ops FILE` | Build an isolated candidate and report changes to clips and layers | plan ID, revisions, resolved changes | 7 |
| `dalcy edit apply --plan PLAN` | Replace the matching base with the inspected candidate | revision and application status | 7 |
| `dalcy deliver --render RECEIPT --out DIR` | Publish the selected full render and its replay bundle together | delivery paths and digests | 7 |
| `dalcy replay BUNDLE --media-dir DIR --out DIR --json` | Rebuild a delivered cut in a fresh directory and compare it with the recorded result | stage and hash comparisons | 7 |
| `dalcy init [dir]` | Write a starter `edit.dalcy.yaml` listing the media files found in `dir` | file | 9 |

The project file is `edit.dalcy.yaml` in the current directory unless `-p <file>` says otherwise. Exit codes:
0 success, 1 project problems, 2 ffmpeg failed, 3 a verify check failed. When ffmpeg fails, dalcy prints its last
20 lines of stderr and the path of the full log.

dalcy writes its working files next to the project in `.dalcy/`: the last graph and command (`graph.txt`,
`render.sh`), ffmpeg logs, stills, and later transcripts. From task 7, this directory also holds unaccepted
plans and their previews. Deleting a plan discards its ID. The agent can generate a new plan from the
operation list and current project.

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
| Ordered JSON operation batches, schema versions, assigned IDs, parent records and pre/post digests | Apply the same decisions in the same order, including repairs, anchor rewrites and reordered layers. |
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

**Measured on FFmpeg n9.1-15.** A scratch runner rendered the five-edit cut twice from the same verified
source files and saved graph. Both fresh capped processes used one software encoder thread, H.264, AAC stereo
and stripped input metadata. Both produced 36 frames and the same MP4 SHA-256,
`2c4d52c33fad5441372bae7af229b313c4fd4d4d8becd1930781d49c61bae95c`.
Independent decodes also matched on YUV frames, PCM samples and frame timing. This checks one local runtime
and one edit. Cross-machine identity and the proposed Dalcy replay command still need implementation tests.

## 5. Compiling a render

### Steps

1. **Load.** Parse the YAML strictly, resolve media paths against the project file, `ffprobe` each media file
   once (cached in `.dalcy/probe/` by path, size and modification time).
2. **Resolve times.** Convert every time to a frame number at `output.fps`. Place each clip on its track (pinned
   start, or end of the previous clip minus any transition). Report overlaps, `out` past the end of the source,
   `in >= out`, transitions longer than either clip, and keyframes outside the clip.
3. **Build the graph.** Produce one ffmpeg command and one filter graph file. The graph has four layers:
   per-clip chains, per-track assembly, stacking and mixing, and the output chain.
4. **Write and run.** Write the graph to `.dalcy/graph.txt` and the full command to `.dalcy/render.sh`, then run
   `ffmpeg -/filter_complex .dalcy/graph.txt ...`. Progress comes from `-progress pipe:1` and is printed as
   percent of timeline frames.
5. **Check.** From task 3, run `verify` on the output and write a contact sheet (section 6).

### Per-clip chain

Each media clip gets its own ffmpeg input, opened without `-ss`, so decoding starts at the first frame of the
source. The chain converts the source to `output.fps` and then selects frames by number, which the measurements
in section 1 showed to be exact. For a clip with `in: 1s`, `out: 4s` at 24 fps:

```
[3:v] fps=24, trim=start_frame=24:end_frame=96, setpts=PTS-STARTPTS,
      scale=1920:1080:force_original_aspect_ratio=decrease, pad=1920:1080:-1:-1:black, setsar=1,
      format=yuv420p, <effects> [c3v];
[3:a] aresample=48000, aformat=channel_layouts=stereo,
      atrim=start_sample=48000:end_sample=192000, asetpts=PTS-STARTPTS, <audio effects> [c3a]
```

`start_frame` is `in` times `output.fps`, counted from the first frame of the source. Decoding from the start
costs time on long sources: a cut 30 minutes into a file decodes those 30 minutes first. Input seeking (`-ss`)
would avoid that, but it moves the frame grid that `fps` builds when the source and output rates differ. Section 1
shows a one-frame shift. Seeking comes back in a later task, when a real project needs it, and only together with
a barcode test (section 6) that compares its frames with the decode-from-start result.

### Per-track assembly

A track becomes one video stream and one audio stream:

- Hard cuts and gaps are joined with `concat` (gaps become `color` or `anullsrc` segments of the right length).
- A transition joins two neighbours with `xfade=transition=<kind>:duration=<L>:offset=<O>` and
  `acrossfade=d=<L>`, where dalcy computes `O` as the length of the stream so far minus `L`.
- Later video tracks are built in `yuva420p` so their gaps and text backgrounds stay transparent.

The graph then has one `overlay` per upper video track, not one per clip.

When a project has `layers`, bound their endpoints by the composed picture’s exclusive end. Process the
full-size stacked video in layer list order before draft scaling or encoding.
[Render order and limits](layering.md#render-order-and-limits) defines the filter paths.

### Stacking, mixing and output

```
[t0v][t1v] overlay=eof_action=pass:format=auto [s1]; ...
[t0a][t1a][t2a] amix=inputs=3:normalize=0:duration=longest [mix]
[mix] loudnorm=I=-16:TP=-1.5:LRA=11:measured_I=...:linear=true [outa]
```

`amix` divides every input by the number of inputs unless `normalize=0` is set. The loudness step runs only when
`output.loudness` is set: dalcy renders the mix once with `loudnorm` in measure mode (audio only, fast), then
passes the measured values into the real render. Both studies measured this two-pass method within 0.2 LU of
target.

### Keyframes into formulas

dalcy turns a list of keys into one ffmpeg expression. The title in the sample has y keys 0 s → 120 and
1 s → 0 with `ease: out`, and starts at 0.5 s on the timeline. Its `overlay` y option becomes:

```
y='if(lt(t-0.5,0), 120, if(lt(t-0.5,1), 120+(0-120)*(1-pow(1-(t-0.5)/1,2)), 0))'
```

Each catalog entry records what `t` means for its filter, because it differs:

- In a per-clip chain after `setpts=PTS-STARTPTS`, `t` is time from the clip's start.
- In `overlay`, `t` is timeline time, so dalcy subtracts the clip's start.
- In `drawbox`, `t` is the box's line thickness. The first study rendered an empty green screen because of this.
- Some filters evaluate their expressions once unless told otherwise: `scale` and `eq` need `eval=frame`, and
  `volume` needs `eval=frame`.

An option that takes no expression but can change while running (flag `T` in `ffmpeg -h filter=<name>`, such as
`colorchannelmixer` `aa` for opacity) is animated with `sendcmd` and its `[expr]` form, which the first study
showed moves smoothly between keys. An option with neither gets a constant value only; `check` reports an animated
value for it as an error.

Volume keys are written in dB and interpolated in dB, then converted: `volume=eval=frame:volume='pow(10,(<dB
expression>)/20)'`.

### Effect catalog

The catalog is Go code: one entry per effect, giving its parameters, which are animatable, the filters it emits,
and its test. The first version has these:

| Effect | Parameters (animatable in bold) | ffmpeg |
|---|---|---|
| `transform` | **x**, **y**, **scale**, **rotate**, anchor | `scale` with `eval=frame`, `rotate`, `overlay` x/y onto a transparent canvas |
| `opacity` | **value** | `format=yuva420p`, `colorchannelmixer` `aa` |
| `crop` | w, h, **x**, **y** | `crop` |
| `color` | **exposure**, **contrast**, **saturation**, **gamma**, **temperature** | `eq` with `eval=frame`, `colortemperature` |
| `curves` | per-channel points | `curves` |
| `lut` | file | `lut3d` |
| `fade_in`, `fade_out` | length | `fade`, `afade` |
| `volume` (clip field) | **dB** | `volume` with `eval=frame` |
| `audio_eq` | bands | `equalizer`, `highpass`, `lowpass` |
| `denoise` | strength | `afftdn` |
| `duck` (track) | key track, amount | `sidechaincompress` |
| `filter` | raw ffmpeg filter text | inserted as written; see owner choice 6 |

Qualifiers, power windows, keying, speed changes and stabilizing come after the first version (task list).

### Rules learned from the studies

| ffmpeg behaviour | Compiler rule |
|---|---|
| `maskedmerge` with a gray matte on YUV mixes colour wrongly | Convert both inputs and the matte to `gbrp` first |
| `blend` modes on YUV give wrong colours | Convert to `gbrp` first |
| `gblur` animated through `sigma` alone keeps the vertical blur | Animate `sigma` and `sigmaV` together |
| `pad` after an animated `scale` stops the render | Never `pad` after animated scaling; place the frame with `overlay` |
| `scale`, `eq`, `volume` evaluate once by default | Always set `eval=frame` when a value is animated |
| `amix` divides by the input count | Always `normalize=0` |
| Mono sources upmix 3 dB quieter per side | `aformat=channel_layouts=stereo` in every clip chain, level checked in tests |
| `-filter_complex_script` removed in 9.1 | Pass the graph with `-/filter_complex <file>` |
| `find_rect` 9.1 changed defaults and reports wrong positions | Not used for tracking |

Each rule has a test in the compiler's test suite that renders a few frames and checks pixel values or levels.

### Size limits

The measurement in section 1 puts one input at about 12 MB at 960x540. The first version renders in one ffmpeg
run, and `check` warns above a clip count that task 1 sets by measuring 1080p sources. A later task renders long
timelines in pieces: video in chunks of at most that many clips, cut where no transition crosses, audio in one
pass (audio inputs are small), then joined without re-encoding the video. That task starts only when a real project reaches the limit.

## 6. How the AI sees and checks results

### Eyes

- `dalcy still --at T` compiles only the clips that cover time T and renders one frame. `--without <id>` renders
  the same frame with that clip's effects removed, for before/after. From task 7 it can also skip one named
  layer. Stills and ranges resolve layer times against the full project before selecting frames.
- `dalcy sheet` renders a grid of stills, by default one every second up to 48, each labelled with its timeline
  time and the clip id under it. An agent finds a wrong cut or an empty frame here without watching the video.
- `dalcy render --range A-B --draft` renders a few seconds at 480p with `-preset ultrafast`, for checking motion
  and sound.
- `dalcy scope --at T` (task 7) writes waveform and vectorscope images for color work.

### Numbers

`dalcy measure` runs one ffmpeg pass with `ebur128`, `silencedetect`, `blackdetect`, `scdet` and `signalstats`
and writes JSON:

```json
{"duration_s": 9.5, "frames": 228, "size": "1920x1080", "fps": 24,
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
| Size, rate, codecs | they differ from `output` |
| Black | a black range of 0.5 s or more lies where a visible clip plays (warning) |
| Silence | a silent range of 0.5 s or more lies where a clip plays sound at -30 dB or louder (warning) |
| Cuts | no cut is detected within 1 frame of a hard cut between two different media files (warning) |
| Loudness | `output.loudness` is set and the result is more than 1 LU away, or true peak is above -1 dB |

`render` always writes `out.verify.json` and `out.sheet.png`. The agent's instructions (a short `AGENTS.md`
section, written in task 3) tell it to read both after every render, because the studies found wrong pictures
that exited 0 and passed every number.

### Test footage for dalcy itself

The repository's tests use generated clips only: `testsrc2` pictures with a frame barcode, a row of 16 black or
white blocks drawn with `geq` from the bits of the frame number (`bitand(N, pow(2,k))`), and a tone per clip.
A test renders a project, reads the blocks back from each output frame, and knows exactly which source frame
landed at each timeline frame. That catches off-by-one trims, wrong transition offsets and wrong speed. Tones
of different pitch per clip let tests find each clip's sound in the mix.

## 7. AI pieces outside ffmpeg

| Need | First version | Later |
|---|---|---|
| Deciding the edit | the driving agent | owner choice 1 (`dalcy ask`) |
| Words with times | none | `dalcy transcribe` runs whisper.cpp (owner choice 5), writes JSON; the agent cuts by words |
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
- Import from or export to Resolve, Premiere or OpenTimelineIO. A later task may write OTIO, if wanted.
- Smooth optical-flow slow motion beyond `minterpolate`.
- Color management beyond `zscale`/`colorspace` (no ACES or OpenColorIO).
- Rendering on more than one machine.

## 9. Code layout

Go, one module `github.com/dalcyhq/dalcy`, one binary. Go fits: dalcy is a compiler from a data file to a command
line plus process control, and needs no media library because ffmpeg runs as a separate process. The Python-only
pieces the studies found (OpenTimelineIO, Whisper bindings, OpenCV) are outside the first version, and section 7
calls them as separate programs.

| Package | Job |
|---|---|
| `cmd/dalcy` | Parse the command line, print text or JSON |
| `internal/project` | Load and validate YAML, resolve times to frames, place clips |
| `internal/compile` | Build the filter graph and ffmpeg arguments from a resolved project |
| `internal/fx` | Effect catalog and keyframe-to-formula conversion |
| `internal/ffmpeg` | Find and version-check `ffmpeg`/`ffprobe`, run them, read progress, probe files |
| `internal/inspect` | Stills, sheets, measure, verify |
| `testdata/` | Script that generates barcode test clips; small projects with expected results |

Dependencies: `github.com/goccy/go-yaml` (strict decoding that reports line and column), the standard library
for the rest, including the command line. dalcy finds ffmpeg on `PATH` or through `DALCY_FFMPEG`, and refuses a
version older than the one it is tested with (owner choice 4).

## 10. Owner choices

1. **Who calls the AI model.**
   - *External agent drives dalcy (recommended for now).* dalcy stays a plain tool with no API key, no network use
     and no prompt code. Claude Code already reads files, runs commands and looks at images. It costs a separate
     agent session to do AI editing.
   - *dalcy calls the Claude API itself (`dalcy ask "cut a 30 s trailer"`).* An embedded agent can take the
     owner’s request. It costs an API key, per-call spending, and prompt code to maintain inside dalcy.
   - I recommend the first now, because the first five tasks need no model calls, and adding `dalcy ask` later
     reuses every command unchanged.
2. **Project file format.**
   - *Keep YAML for the project (recommended).* The existing examples and comments survive. Agents submit
     edits as typed JSON operations. The loader still needs strict handling of YAML types and indentation.
   - *Use JSON for both.* One encoding simplifies parsing. It requires converting the project examples and
     loses YAML comments. Either encoding needs the same edit semantics, validation and resolved change report.
   - *TOML.* Good for flat settings, poor for long nested lists of clips and keys.
3. **Time notation.**
   - *Seconds and frames, `2.5s` / `60f` (recommended).* Agents compute in seconds; frames are exact.
   - *Add timecode `00:00:02:12`.* Familiar to editors. It costs a third parser and drop-frame questions for
     29.97 fps.
4. **Supported ffmpeg version.**
   - *9.1 only (recommended).* One version to test; it is installed at `~/.local/bin/ffmpeg`. It costs users of
     distro packages (Ubuntu ships 6.1) a separate download.
   - *Also 6.1.* Works with `apt install ffmpeg`. It costs a second graph-passing path
     (`-filter_complex_script`), a different way to detect runtime options (`ffmpeg -filters` shows `C` in 6.1),
     different `find_rect` defaults, and a second CI job.
5. **Speech-to-text.**
   - *whisper.cpp program, installed separately (recommended).* Runs on this machine's GPU, sends nothing out. It
     costs an install step and a model download (hundreds of MB to a few GB, by model size).
   - *ffmpeg's `whisper` filter.* One program fewer, but the installed 9.1 static build has it turned off
     (`--disable-whisper`), so it needs a custom ffmpeg build.
   - *A cloud speech API.* No install, and accurate. It sends the owner's audio to a third party and costs per
     minute.
6. **Raw ffmpeg filters in the project file (`filter: "hqdn3d=4"`).**
   - *Allow, with a warning from `check` (recommended).* An agent that knows ffmpeg can use any of its filters
     today. It costs checks: dalcy cannot know what the filter does, so `verify` treats it as unknown.
   - *Catalog only.* Every effect is tested. It costs a code change for each new effect.
7. **Real footage in the repository.**
   - *Generated test clips only; real clips stay outside git (recommended).* The repository stays small and has no
     licence notices to keep. The owner-visible demo in task 1 reads clips from a local folder.
   - *Commit a few short Tears of Steel clips (CC BY 3.0, 2–5 MB each).* Anyone can run the demo after cloning. It
     costs repository size and an attribution file.

## 11. Tasks

Each task ends with something the owner can watch or run. A task is done when its result exists and its tests
pass in CI.

1. **Three-cut edit.** `internal/project` (load, times, placement for one video track), `internal/compile`
   (per-clip chains decoded from the start, `concat`, linked sound, output encode), `internal/ffmpeg` (find,
   version check, run), commands `probe`, `check`, `render`. `render` writes the MP4 plus `.dalcy/graph.txt` and
   `.dalcy/render.sh`; it does not verify or write a sheet yet. Tests: barcode clips at 25 fps rendered to 24 fps
   must show the expected source frame at every output frame, and each clip's tone must sit under its own
   frames. `examples/tos/edit.dalcy.yaml` names its three source files (`ship.mp4`, `celia.mp4`, `thom.mp4`,
   cut from Tears of Steel, © Blender Foundation, CC BY 3.0), their cut ranges (0.5–3.5 s, 1–4 s, 2–5 s) and the
   attribution; the clips themselves stay in a local folder outside git (owner choice 7). CI downloads one
   pinned static ffmpeg 9.1 archive that holds both `ffmpeg` and `ffprobe`, checked against a SHA-256 kept in
   the repository; task 1 records the archive's URL, because the origin of the local 9.1 install is not written
   down. *Owner sees:* `examples/tos/out.mp4`, three Tears of Steel shots cut together with their sound, plus
   the `render.sh` that made it.
2. **Eyes.** `still`, `sheet`, `graph`, `--range`, `--draft`. *Owner sees:* a labelled contact sheet of the task 1 edit,
   and a 3 s draft render with the time it took.
3. **Checks.** `measure`, `verify`, `out.verify.json`, the `AGENTS.md` instructions for agents. *Owner sees:* a
   deliberately truncated copy of the task 1 output (`ffmpeg -t 8 -c copy`) failing `verify` on length and frame
   count with exit code 3, and the message it gives.
4. **More tracks.** Upper video tracks, audio tracks, gaps, image and color clips, `amix`. *Owner sees:* the edit
   with a logo in the corner and music under it.
5. **Transitions.** `xfade`, `acrossfade`, offsets, frame-exact tests. *Owner sees:* the same edit with
   dissolves and a wipe.
6. **Keyframes.** Formula builder, `sendcmd` path, `transform`, `opacity`, `volume` keys, `fade_in/out`.
   *Owner sees:* a title that slides in and fades out, music that fades at the end.
7. **Color and titles.** `color`, `curves`, `lut`, text clips, `scope`. *Owner sees:* a graded version beside
   the ungraded one in one sheet. Add the [proposed layer format](layering.md#what-follows-an-edit) and
   its validation to `check`, `graph`, `render`, `still` and `--range`. Render the shared grade and fixed corner
   over a dissolve. Compare both orders, inside/outside pixels, boundary frames, upper titles, unchanged audio
   and still/range agreement against a full render. Place rectangle edges inside draft pixels and compare the
   draft with a downscaled full-size control using identical conversions. With 24 video frames and 48 frames’
   worth of sound, test an omitted end, the last valid frame, a layer crossing frame 24, one wholly in the tail
   and a still at frame 24. Ship the first [agent edit operations](layering.md#plan-five-edits-in-one-request)
   here. Test the five-edit batch through plan, candidate stills and render, apply and reload. Verify the
   changed inputs under a fixed layer, reported end-anchor rewrite, unchanged project on rejection,
   isolated artifacts, stale-base detection and apply retries. Split a clip pinned at 10f into [10,16) and
   [16,22) and keep its layer end at 22f. Verify that assigning IDs preserves rendered frames. Deliver the cut
   and [replay it](#recording-and-replaying-a-delivery) from a clean directory with relocated originals and
   a relocated font used in the graph. Require equal portable graphs and decoded frames. Select the first
   of two different full renders of one plan and require its receipt’s bytes in the delivery. Change those
   bytes before copying and require a digest error with no published directory.
   Compare each revision, decoded video/audio/timing and file bytes. Test a changed input, missing font,
   unavailable tool build, saved model output with the model offline, and a retry after an interrupted apply.
8. **Footage understanding.** `scenes`, `silence`, `transcribe` (whisper.cpp), `captions`. *Owner sees:* an
   agent-made cut of an interview clip that removes the pauses, with burned-in captions.
9. **Project setup.** Add `init` with stable clip IDs. *Owner sees:* the task 1 cut rebuilt by the agent from
   the starter project and an operation list. When speed changes arrive after task 10, test edge resolution
   after retiming.
10. **Audio finishing.** `audio_eq`, `denoise`, `duck`, two-pass loudness. *Owner sees:* the edit with music
    that dips under speech and a measured -16 LUFS.

After task 10, in order of expected use: qualifiers and power windows (in `gbrp`), keying, speed and speed
ramps, stabilizing, input seeking for long sources (checked frame by frame against decoding from the start),
chunked rendering for long timelines, `dalcy ask` (if chosen), OTIO export, external
tracking and mattes.
