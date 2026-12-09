You edit video by writing a project file, `edit.dalcy.yaml`, and running dalcy on it. dalcy compiles the file to one
ffmpeg command, so the same file always gives the same render. Add `--json` to any command to read its result as one
JSON object. A failed command writes its diagnostics to stderr and exits nonzero.

Exit codes: 0 success, 1 the request or project has problems, 2 ffmpeg or ffprobe is missing or failed, 3 a verify check
failed.

## Steps

1. Look at the raw files first. `dalcy probe <file>...` gives size, frame rate and length. `dalcy sheet <file>` writes a
   grid of labelled stills, which you open with your image reader. `dalcy scenes <file>` and `dalcy silence <file>` list
   cut points and silent ranges, and `dalcy transcribe <file>` lists words with times.
2. Start a project with `dalcy init [dir] [file...]`, or write `edit.dalcy.yaml` yourself (see the `project` topic).
   Give every clip an `id`.
3. Run `dalcy check`. Fix every diagnostic. Each one names its place in the file, such as `tracks[0].clips[2].out`, and
   its line.
4. Look at one spot before you render everything. `dalcy still --at 12.5s` writes one frame. `dalcy render --range
   10s-15s --draft` renders five seconds at 480p. `dalcy sheet` shows the whole timeline. Previews go to
   `.dalcy/preview/` and never replace the output file.
5. Run `dalcy render`. It writes the output file, `<output>.verify.json` and `<output>.sheet.png`. Exit code 3 means a
   verify check failed. Never deliver that render: fix the cause and render again.
6. After every full render, read `<output>.verify.json` AND open `<output>.sheet.png`. Report or fix every `warn` check.
   Compare each still on the sheet with the shot you were asked for. Passing checks do not show that the right shot is
   on screen (see the `checks` topic).

`--range` and `--draft` renders are not verified.

## Changing a project that exists

`dalcy edit plan --base REVISION --ops FILE.json` adds the JSON array of ops to the end of `ops` and checks the result
without touching the project. `dalcy check --json` gives the project's `revision`. The report gives a plan ID. Pass
`--plan ID` to `check`, `graph`, `render`, `still`, `sheet` and `scope` to look at the candidate. When it is right,
`dalcy edit apply --plan ID` replaces the project, and fails with `stale_base` if the project changed since the plan.

## Other tools

- `dalcy graph` prints the ffmpeg command and filter graph without running it.
- `dalcy scope --at T` writes video scopes of one frame.
- `dalcy measure <file>` and `dalcy verify <file>` run the numbers and the checks on any rendered file.
- `dalcy captions` writes an SRT from the transcripts of the clips, and `dalcy captions import <file>` takes an existing
  `.srt` or `.vtt`.
- `dalcy export otio` writes the program as an OpenTimelineIO file.
- `dalcy render --chunks N --jobs J` renders the picture in N parts and joins them, for a long timeline.

The project file is `edit.dalcy.yaml` in the current directory unless `-p FILE` names another. Media paths are relative
to the project file.
