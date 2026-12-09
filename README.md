# dalcy

dalcy is a headless video editor. An AI agent or a person at a shell edits a project file that describes the
timeline, and dalcy renders it with ffmpeg.

The name comes from Jeanne d'Alcy, actress and wife of Georges Méliès.

`probe`, `check`, `render`, `graph`, `still`, `sheet`, `scope`, `measure` and `verify` work for cuts, dissolves,
wipes, slides, circles and dips to black or white on video and audio tracks, with gaps, image, color and text clips, keyframed position, size, rotation, opacity
and volume, fades, color, tone curve and lookup table changes, and ordered range cuts and color layers. `dalcy guide` prints the instructions an agent needs to edit with them.
`dalcy export otio` writes the tracks as an OpenTimelineIO file for an NLE.
`docs/design.md` describes the project file and the whole editor.

## Requirements

Go 1.26 and FFmpeg 9.1 or newer. dalcy finds `ffmpeg` on `PATH` or through `DALCY_FFMPEG`.
`transcribe` and `captions` also need an ffmpeg built with `--enable-whisper` and a whisper.cpp model
(`--model` or `DALCY_WHISPER_MODEL`): `ggml-base.en.bin` for English, a multilingual one such as `ggml-small.bin`
with `--language ja` for Japanese. Burned-in Japanese captions need a font with Japanese glyphs (`fonts-noto-cjk`).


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

### Starting a project

`dalcy init` writes a project that plays each file whole, and `range.cut` ops trim it. This rebuilds the first
three-shot cut from the `examples/tos/media/` shots (the files are named in the order they play):

```sh
cd examples/tos/media
dalcy init . ship.mp4 celia.mp4 thom.mp4 --size 1920x1080
dalcy edit plan --base "$(dalcy check --json | jq -r .revision)" --ops ops.json
dalcy edit apply --plan <ID>
```

`ops.json` holds the cuts, last first so that each one's frames are still where the plan says:
`range.cut` 317f-341f, 197f-245f, 195f-197f, 99f-123f, 84f-99f and 0f-12f.

### Interview with pauses cut and captions

`examples/interview/` shows a minute of an interview with the physical geographer Hannah Cloke, from
["Interview on extreme weather with physical geographer Hannah Cloke"](https://commons.wikimedia.org/wiki/File:Interview_on_extreme_weather_with_physical_geographer_Hannah_Cloke_%E2%80%93_The_Royal_Society.webm),
© The Royal Society, [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/), shortened and re-encoded.
The pauses are `range.cut` ops found with `dalcy silence`, and `captions.srt` came from `dalcy captions`
(needs the whisper-enabled ffmpeg and model named above). Rendering needs neither.

```sh
examples/interview/fetch.sh
go run ./cmd/dalcy render -p examples/interview/edit.dalcy.yaml
```

### Japanese captions

`examples/ja/` shows a minute of a spoken Japanese Wikipedia article with burned-in Japanese captions. It is from
[「女神湖」](https://commons.wikimedia.org/wiki/File:%E6%97%A5%E6%9C%AC%E8%AA%9E%E7%89%88%E3%82%A6%E3%82%A3%E3%82%AD%E3%83%9A%E3%83%87%E3%82%A3%E3%82%A2_%E9%8C%B2%E9%9F%B3%E8%A8%98%E4%BA%8B%E3%80%8C%E5%A5%B3%E7%A5%9E%E6%B9%96%E3%80%8D2026%E5%B9%B41%E6%9C%882%E6%97%A511%E6%99%8252%E5%88%86.ogg)
by 麦茶亭しげちー, [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/), cut to one minute. `captions.srt`
came from `dalcy captions --model ggml-small.bin` and keeps whisper's misreadings.

```sh
examples/ja/fetch.sh
go run ./cmd/dalcy render -p examples/ja/edit.dalcy.yaml
```

## License

This software, including its source code, is **source-available** and is licensed under the
[PolyForm Noncommercial License 1.0.0](LICENSE).

* **The license terms control.** The [license](LICENSE) lists the permitted purposes and the conditions.
  Noncommercial uses it permits, such as personal, research, educational and nonprofit use, cost nothing.
* **Commercial use requires a separate license.** Commercial use, including internal business use, needs a separate
  commercial license from the copyright holder, unless the noncommercial license permits it.
* **A free copy grants no commercial permission.** Downloading, installing, or copying the software at no charge does
  not permit commercial use.
* **To obtain a commercial license,** contact the author on Bluesky
  at [@lestrrat.bsky.social](https://bsky.app/profile/lestrrat.bsky.social).
* **The example clips keep their own license.** The *Tears of Steel* shots that `examples/tos/fetch.sh` downloads are
  © Blender Foundation and stay under [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/).
* **The interview clip keeps its own license.** The excerpt that `examples/interview/fetch.sh` downloads is © The Royal
  Society and stays under [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/).
* **The Japanese recording keeps its own license.** The excerpt that `examples/ja/fetch.sh` downloads, and the
  `examples/ja/captions.srt` made from it, are by 麦茶亭しげちー under
  [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).
