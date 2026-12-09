# dalcy

dalcy is a headless video editor. An AI agent or a person at a shell edits a project file that describes the
timeline, and dalcy renders it with ffmpeg.

The name comes from Jeanne d'Alcy, actress and wife of Georges Méliès.

`probe`, `check` and `render` work for hard cuts on one video track, with each clip's own sound. `docs/design.md`
describes the project file and the whole editor.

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
filter graph is `graph.txt` beside it.
