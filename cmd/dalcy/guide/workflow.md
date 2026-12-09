You edit video by writing a project file, `edit.dalcy.yaml`, and running dalcy on it. The `commands` topic lists every
command with its flags and exit codes. The `project` topic lists every field.

## Steps

1. Look at the raw files first: `dalcy probe`, `dalcy sheet`, `dalcy scenes`, `dalcy silence` and `dalcy transcribe`.
2. Start the project with `dalcy init`, or write `edit.dalcy.yaml` yourself. Give every clip an id.
3. Run `dalcy check`. Fix every diagnostic.
4. Look at one spot before you render everything: `dalcy still`, a draft or range of `dalcy render`, or `dalcy sheet`.
5. Run `dalcy render` with `--report`. Without `--report` the render writes only the output file.
6. After every full render, read `<out>.verify.json` and open `<out>.sheet.png`, where <out> stands for the project's output
   file without its extension. Report or fix every `warn` check. If a verify
   check fails, do not deliver that render: fix the cause and render again.
7. Compare each still on the sheet with the shot you were asked for. Passing checks do not show that the right shot is
   on screen.

To change a project that exists, use `dalcy edit plan`, look at the candidate with the same commands, then use
`dalcy edit apply`.

Other commands: `dalcy graph`, `dalcy scope`, `dalcy measure`, `dalcy verify`, `dalcy captions`, `dalcy captions import`
and `dalcy export`.

## A session

A test runs these lines in a project folder that holds the example project of the `project` topic and its media. Each
line exits 0, and the run produces `out.verify.json`, `out.sheet.png` and the files in `.dalcy/preview/`.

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
