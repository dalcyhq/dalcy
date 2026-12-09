You edit video by writing a project file, `edit.dalcy.yaml`, and running dalcy on it. dalcy compiles the file to one
ffmpeg command, so the same file gives the same render. The `commands` topic lists every command, its flags and its exit
codes. Most commands print JSON when you ask for it, which is easier to read than text.

## Steps

1. Look at the raw files first. `dalcy probe` reports size, frame rate and length. `dalcy sheet` writes a grid of
   labelled stills that you open with your image reader. `dalcy scenes` and `dalcy silence` list cut points and silent
   ranges, and `dalcy transcribe` lists words with times.
2. Start the project with `dalcy init`, or write `edit.dalcy.yaml` yourself (see the `project` topic). Give every clip
   an id, so later edits can name it.
3. Run `dalcy check`. Fix every diagnostic. Each one names its place in the file and its line.
4. Look at one spot before you render everything. `dalcy still` writes one frame, `dalcy render` can render a range as a
   draft, and `dalcy sheet` shows the whole timeline. Previews go to `.dalcy/preview/` and never replace the output.
5. Run `dalcy render`. It writes the output file, `<output>.verify.json` and `<output>.sheet.png`. When a verify check
   fails, the exit code says so. Never deliver that render: fix the cause and render again.
6. After every full render, read `<output>.verify.json` AND open `<output>.sheet.png`. Report or fix every `warn`
   check. Compare each still on the sheet with the shot you were asked for. Passing checks do not show that the right
   shot is on screen (see the `checks` topic).

A draft or range render is a preview and is not verified.

## Changing a project that exists

`dalcy edit plan` adds ops to a candidate copy of the project and checks it, without touching the project. Look at the
candidate with the same commands you use on the project, then `dalcy edit apply` replaces the project. It fails when the
project changed after the plan was made.

## Other tools

- `dalcy graph` prints the ffmpeg command and filter graph without running it.
- `dalcy scope` writes video scopes of one frame.
- `dalcy measure` and `dalcy verify` run the numbers and the checks on any rendered file.
- `dalcy captions` writes an SRT from the transcripts of the clips, and `dalcy captions import` takes an existing SRT or
  VTT file.
- `dalcy export` writes the program as an OpenTimelineIO file.

The project file is `edit.dalcy.yaml` in the current directory unless a command is told another. Media paths are
relative to the project file.
