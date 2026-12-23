# dalcy

**Agentic Video Editing. Editing as Code.**

Your agent writes the edit. dalcy checks it, renders it and checks the render. Define once, render repeatedly.

dalcy rendered this loop from the [example below](#a-first-cut). Footage: *Tears of Steel*, © Blender Foundation,
[mango.blender.org](https://mango.blender.org), [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/).

<img src="docs/readme/hero.webp" width="640" alt="Three Tears of Steel shots joined by a dissolve and a wipe, with the title TEARS OF STEEL over the first">

dalcy is a command-line video editor made to be driven by a coding agent. The edit is a YAML project file,
`edit.dalcy.yaml`: the media, the part of each shot to use, effects, titles, transitions, sound and the output format.
dalcy checks the file, renders it with FFmpeg and checks the render against the file. It is one Go binary. FFmpeg
does the render's decoding, filtering and encoding, and ffprobe reads the media's metadata.

Ask Claude Code or another coding agent for a cut in plain words. The agent runs `dalcy guide`, writes the project
file, looks at the stills and checks dalcy makes, and fixes the file until the render matches. You keep the file. You
can read it, review it in git and render it again without the agent.
[See a real run](https://dalcyhq.github.io/agents.html).
[Visit the dalcy website](https://dalcyhq.github.io/).

<img src="docs/readme/flow.svg" alt="The agent writes edit.dalcy.yaml. dalcy reads it and runs FFmpeg, which writes out.mp4. dalcy verifies the video against the project and gives the agent stills, contact sheets and checks as JSON.">

## Why a file

[Editing as Code](https://dalcyhq.github.io/editing-as-code.html) applies the idea of Infrastructure as Code to video.

- **Agent-native.** Every command except `guide` takes `--json`. `dalcy guide` prints the instructions an agent
  follows, from the installed program, so they match its version.
- **Checked before the render.** `dalcy check` reports problems with their line and column where it can. An unknown
  field is an error, and so is a time with no unit.
- **Checked after the render.** `dalcy render --report` writes a verify report and a contact sheet of the output.
  `dalcy verify` compares a video file with the project and exits 3 when a check fails.
- **Reproducible.** `dalcy render` reads the project file, the footage and the files the project names. It needs no
  agent and no AI model.
- **Reviewable.** The edit is plain text that git can diff. `dalcy edit plan` and `dalcy edit apply` change a project
  with a list of operations. `edit plan --base` refuses a plan written against another revision of the file.
- **No window.** An agent sees the edit through files dalcy writes: stills, contact sheets, scopes, drafts and filter
  graphs.

## Install

```sh
go install github.com/dalcyhq/dalcy/cmd/dalcy@latest
```

dalcy needs Go 1.26 to build and FFmpeg 9.1 or newer to run. It finds `ffmpeg` through `DALCY_FFMPEG` or on `PATH`,
looks for `ffprobe` beside it or on `PATH`, and refuses an older FFmpeg. Transcription, caption generation and filler detection also
need an FFmpeg built with `--enable-whisper` and a whisper.cpp model
([Footage understanding](https://dalcyhq.github.io/footage-understanding.html)).

dalcy kills an `ffmpeg` or `ffprobe` that makes no progress for 10 minutes. Set `DALCY_STALL_TIMEOUT` to another
duration such as `30m`, or to `0` for no limit. On Linux, ffmpeg also ends when dalcy does.

To shorten awkward pauses and remove speech fillers, run `dalcy tighten --clip ID` in a project.
Preview and apply the edit plan to keep each removal as a separate operation.
See [Tightening a clip](docs/tighten.md) and the [before and after examples](https://dalcyhq.github.io/tighten.html).

## A first cut

The footage is from *Tears of Steel*, © Blender Foundation, [mango.blender.org](https://mango.blender.org),
[CC BY 3.0](https://creativecommons.org/licenses/by/3.0/). `fetch.sh` downloads three shots and the music into
`examples/tos/media/` and makes a logo there with ffmpeg. It needs ffmpeg, curl and `bc`.

```sh
git clone https://github.com/dalcyhq/dalcy
cd dalcy/examples/tos
./fetch.sh
```

Save this as `cut.dalcy.yaml` in `examples/tos`. It cuts three shots, joins them with a dissolve and a wipe, and puts
a title over the picture from 0.5 s to 2.5 s.

```yaml
version: 1
output:
  file: cut.mp4
  size: 960x400
  fps: 24
media:
  ship: media/ship.mp4
  celia: media/celia.mp4
  thom: media/thom.mp4
tracks:
  - name: main
    kind: video
    clips:
      - {id: ship, media: ship, in: 0.5s, out: 3.5s}
      - {id: celia, media: celia, in: 1s, out: 4s, transition: {kind: dissolve, length: 12f}}
      - {id: thom, media: thom, in: 2s, out: 5s, transition: {kind: wiperight, length: 12f}}
  - name: titles
    kind: video
    clips:
      - id: title
        text: "TEARS OF STEEL"
        at: 0.5s
        length: 2s
        style: {font: "DejaVu Sans:bold", size: 64, color: white}
```

```sh
dalcy check -p cut.dalcy.yaml
dalcy render --report -p cut.dalcy.yaml
```

`check` prints `cut.dalcy.yaml: ok: 4 clips, 192 frames (8s) at 960x400, 24 fps`. `render` writes `cut.mp4`
and verifies it against the project. With `--report` it also writes `cut.verify.json` with a pass or fail for each
[check](https://dalcyhq.github.io/checks.html), `cut.sheet.png` with one labelled still per second, and
`.dalcy/render.sh` with the FFmpeg command that made the file. The title and the sheet labels need fonts that
FFmpeg finds through fontconfig. To look at an edit without a full render, see [Eyes](https://dalcyhq.github.io/eyes.html).

This is the `cut.sheet.png` that `render --report` wrote, one still per second with its time and clip, as an agent sees it.
Footage: *Tears of Steel*, © Blender Foundation, [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/).

<img src="docs/readme/sheet.webp" width="728" alt="Contact sheet of the cut: eight stills labelled 0.00s ship to 7.00s thom, with the title on the stills at 1 and 2 seconds">

## With an agent

Tell your agent to run `dalcy guide` and follow it. The guide covers the editing loop, every field, effect and
transition of the project file, every check, and every command with its flags. It needs no project and no footage.
[Guide for agents](https://dalcyhq.github.io/guide.html) shows its topics, and
[Agentic video editing](https://dalcyhq.github.io/agents.html) follows one run with Claude Code step by step.

## Features

Each link goes to a page with a clip, still or output that dalcy made, and the commands that made it. The
[features page](https://dalcyhq.github.io/features.html) lists them all.

| Job | What dalcy does |
|-----|-----------------|
| Assemble | [Cut shots in order](https://dalcyhq.github.io/three-cut-edit.html), [start from a folder of footage](https://dalcyhq.github.io/project-setup.html), [run operations in order](https://dalcyhq.github.io/ordered-edits.html), [add video and audio tracks](https://dalcyhq.github.io/tracks.html), [transitions](https://dalcyhq.github.io/transitions.html), [keyframes](https://dalcyhq.github.io/keyframes.html), [speed and ramps](https://dalcyhq.github.io/speed.html), [smooth slow motion](https://dalcyhq.github.io/smooth-slow-motion.html) |
| Look and check | [Stills, contact sheets, drafts and scopes](https://dalcyhq.github.io/eyes.html), [checks against the project](https://dalcyhq.github.io/checks.html), [find scene changes and pauses](https://dalcyhq.github.io/footage-understanding.html) |
| Picture | [Color and titles](https://dalcyhq.github.io/color-and-titles.html), [title styling](https://dalcyhq.github.io/title-style.html), [balance and vignette](https://dalcyhq.github.io/balance-vignette.html), [blur and sharpen](https://dalcyhq.github.io/blur-sharpen.html), [masks and qualifiers](https://dalcyhq.github.io/masks.html), [moving windows](https://dalcyhq.github.io/window-keys.html), [follow a tracker](https://dalcyhq.github.io/follow-track.html), [matte file](https://dalcyhq.github.io/matte-file.html), [keying](https://dalcyhq.github.io/keying.html), [shape mask](https://dalcyhq.github.io/shape-mask.html), [stabilizing](https://dalcyhq.github.io/stabilizing.html), [video noise reduction](https://dalcyhq.github.io/video-denoise.html), [blend modes](https://dalcyhq.github.io/blend-modes.html) |
| Sound and captions | [Audio finishing](https://dalcyhq.github.io/audio-finishing.html), [pitch](https://dalcyhq.github.io/pitch.html), [sound pictures](https://dalcyhq.github.io/sound-pictures.html), [Japanese captions](https://dalcyhq.github.io/japanese-captions.html), [captions import](https://dalcyhq.github.io/captions-import.html) |
| Hand off and scale | [OpenTimelineIO export](https://dalcyhq.github.io/otio-export.html), [input seeking](https://dalcyhq.github.io/input-seeking.html), [chunked rendering](https://dalcyhq.github.io/chunked-rendering.html), [delivery codecs](https://dalcyhq.github.io/delivery-codecs.html), [NVIDIA hardware encoding](https://dalcyhq.github.io/hardware-encoding.html), [copy cut](https://dalcyhq.github.io/copy-cut.html) |

## dalcy-ui

[dalcy-ui](https://github.com/dalcyhq/dalcy-ui) is a separate program, in its first stage. It is a browser page on
your own machine that opens a folder and shows its project as a timeline, with a viewer, scopes and dalcy's jobs. It
runs dalcy for its sheets, stills, drafts and scope checks. [dalcy-ui overview](https://dalcyhq.github.io/ui.html) ·
[Install dalcy-ui](https://dalcyhq.github.io/ui-install.html).

The screenshot shows dalcy-ui's viewer with a draft from dalcy and the browser's scopes. Footage: *Tears of Steel*,
© Blender Foundation, [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/).

<img src="docs/readme/ui.webp" width="720" alt="dalcy-ui showing a draft of the Tears of Steel cut in its viewer, with a waveform, a vectorscope and a histogram under it, and dalcy's finished jobs listed below">

## More examples

Each folder has a `fetch.sh` that downloads its media. The credits for each source are in its `edit.dalcy.yaml`.

- `examples/tos/` grades four clips from three Tears of Steel shots, with a moving title, a logo and music under
  them. Footage © Blender Foundation, [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/). Music: "Local Forecast -
  Elevator", Kevin MacLeod, [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
- `examples/key/` keys a green-screen shot from Tears of Steel over a shot of a balcony. Footage © Blender
  Foundation, [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/).
- `examples/interview/` cuts the pauses from a minute of an interview with Hannah Cloke and burns in captions from
  `dalcy captions`. Footage © The Royal Society, [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/).
- `examples/ja/` burns Japanese captions from `dalcy captions` over a minute of a spoken Japanese Wikipedia article.
  Recording by 麦茶亭しげちー, [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).

[docs/design.md](docs/design.md) describes the project file and the whole editor.

## License

dalcy is source-available under the [PolyForm Noncommercial License 1.0.0](https://dalcyhq.github.io/credits.html#license).
Commercial use that the license does not permit needs a separate license from the author.
