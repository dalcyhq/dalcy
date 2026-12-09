# dalcy

dalcy is a headless video editor. An AI agent or a person at a shell edits a project file that describes the
timeline, and dalcy renders it with ffmpeg.

The name comes from Jeanne d'Alcy, actress and wife of Georges Méliès.

`probe`, `check`, `render`, `graph`, `still`, `sheet`, `scope`, `measure` and `verify` work for cuts, dissolves and
wipes on video and audio tracks, with gaps, image, color and text clips, keyframed position, size, rotation, opacity
and volume, fades, color, tone curve and lookup table changes, and ordered range cuts and color layers. `AGENTS.md` tells an agent how to edit with them.
`docs/design.md` describes the project file and the whole editor.

## Requirements

Go 1.26 and FFmpeg 9.1 or newer. dalcy finds `ffmpeg` on `PATH` or through `DALCY_FFMPEG`.

## Try it

The example cuts three shots from *Tears of Steel*, © Blender Foundation, [mango.blender.org](https://mango.blender.org),
[CC BY 3.0](https://creativecommons.org/licenses/by/3.0/). `fetch.sh` downloads the shots into `examples/tos/media/`
and needs `bc`.

```sh
examples/tos/fetch.sh
go run ./cmd/dalcy check -p examples/tos/edit.dalcy.yaml
go run ./cmd/dalcy render -p examples/tos/edit.dalcy.yaml
```

The render is `examples/tos/out.mp4`. The FFmpeg command that made it is `examples/tos/.dalcy/render.sh`, and its
filter graph is `graph.txt` beside it. The render also writes `out.verify.json`, which compares the file with the
project, and `out.sheet.png`, a still of the file for every second. `dalcy verify <file>` repeats the comparison
for any file and exits 3 when a check fails.

To look at the edit without a full render (`--range`'s end is not included):

```sh
go run ./cmd/dalcy sheet -p examples/tos/edit.dalcy.yaml              # a still every second, labelled
go run ./cmd/dalcy still -p examples/tos/edit.dalcy.yaml --at 3s      # one frame as a PNG
go run ./cmd/dalcy scope -p examples/tos/edit.dalcy.yaml --at 3s      # its waveform and vectorscope
go run ./cmd/dalcy render -p examples/tos/edit.dalcy.yaml --range 2s-5s --draft
```

These write into `examples/tos/.dalcy/preview/`. Sheet labels need a font that FFmpeg can find through fontconfig.

## License

This project is **source-available**, and is licensed under the
[PolyForm Noncommercial License 1.0.0](LICENSE).

* **Noncommercial use is free.** Individuals, hobby and personal projects,
  research, education, nonprofits, and government may use, modify, and
  redistribute it at no cost, subject to the license terms.
* **Commercial / business use requires a separate license.** Any use by or for
  a business, or for commercial advantage, is not permitted under the
  noncommercial license. To obtain a commercial license, reach out on Bluesky
  at [@lestrrat.bsky.social](https://bsky.app/profile/lestrrat.bsky.social).
* **The example clips keep their own license.** The *Tears of Steel* shots that `examples/tos/fetch.sh` downloads are
  © Blender Foundation and stay under [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/).
