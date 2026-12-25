You edit video by writing a project file, `edit.dalcy.yaml`, and running dalcy on it. The `commands` topic lists every
command with its flags and exit codes. The `project` topic lists every field.

## Steps

1. Look at the raw files first: `dalcy probe`, `dalcy sheet`, `dalcy scenes`, `dalcy silence` and `dalcy transcribe`.
2. Start the project with `dalcy init`, or write `edit.dalcy.yaml` yourself. Give every clip an id.
3. Run `dalcy check`. Fix every diagnostic.
4. Look at one spot before you render everything: `dalcy still`, a draft or range of `dalcy render`, or `dalcy sheet`.
5. Run `dalcy render` with `--report`.
6. After every render made with `--report`, read `<out>.verify.json` and open `<out>.sheet.png`, where <out> stands for
   the project's output file without its extension. If you rendered without `--report`, render again with it, because
   files left by an earlier render do not describe the new output. Report or fix every `warn` check. If a verify
   check fails, do not deliver that render: fix the cause and render again.
7. Compare each still on the sheet with the shot you were asked for. Passing checks do not show that the right shot is
   on screen.

To change a project that exists, use `dalcy edit plan`, look at the candidate with the same commands, then use
`dalcy edit apply`. To change a layer that the project already has, plan a `layer.add` with its `id` and pass `--replace`.
With `--before-cuts` new layers go before the first `range.cut`, so their times count the frames that the cuts remove.
For a change that is not an op, such as a new title or a trimmed clip, edit a copy of the project file and pass it with
`--candidate` in place of `--ops`.

Other commands: `dalcy graph`, `dalcy scope`, `dalcy sound`, `dalcy measure`, `dalcy verify`, `dalcy captions`, `dalcy captions import`
and `dalcy export`.

## Tighten a clip

Run `dalcy tighten` with `--clip` set to the clip ID and pass `--json` to get the plan ID. Use `--language` set to
ja for Japanese. English and Japanese need `--model` or the DALCY_WHISPER_MODEL environment variable. Another
language code gets silence trimming. Use the `commands` topic for detection flags.

If the command returns a plan ID, run `dalcy render` with `--plan` set to that ID and pass `--draft`. Listen
around the cuts. Each `range.cut` removes that time across all tracks. Apply the checked plan with
`dalcy edit apply` and `--plan` set to that ID. Delete a cut's operation from the project to undo that removal.
An empty plan ID means there were no cuts.

## Level a clip

Run `dalcy level` with `--clip` set to the clip ID. Use `--water-horizon` for a shot with a clear boundary
between sky and water. Preview the plan with `dalcy still` at the chosen time or `dalcy render` with `--draft`.
Set `--plan` to the plan ID for preview and for `dalcy edit apply`. Check any warning about upscaling the crop.
If the command skips an uncertain shot, set `rotate` by hand in a `clip.level` op.

## A session

A test runs these lines in a project folder that holds the example project of the `project` topic and its media. Each
line exits 0, and the render with `--report` produces `out.verify.json`, `out.sheet.png` and, with the other lines, the files in
`.dalcy/preview/`.

```sh
dalcy probe clip.mp4
dalcy sheet clip.mp4
dalcy scenes clip.mp4
dalcy silence clip.mp4
dalcy check
dalcy graph
dalcy still --at 1s
dalcy scope --at 1s
dalcy render --range 0s-1s --draft
dalcy render --report
dalcy measure out.mp4
dalcy verify out.mp4
dalcy export otio
```
