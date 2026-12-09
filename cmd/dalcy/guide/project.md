The project file is YAML. An unknown field is an error, so a misspelled name stops `dalcy check`.

```yaml
dalcy: 1
output:
  file: out.mp4
  size: 1920x1080
  fps: 24
  audio_rate: 48000
  video: {codec: h264, crf: 18, preset: medium}
  audio: {codec: aac, bitrate: 192k}
  loudness: -16        # LUFS; optional, measured and matched with a constant gain
  limiter: true        # optional; holds the true peak under the limit
media:                 # name -> file, relative to this file
  celia: media/celia.mp4
  music: media/music.mp3
tracks:
  - name: main         # the first video track is the bottom layer
    kind: video
    clips:
      - {id: a, media: celia, in: 1s, out: 4s}
      - id: b
        media: celia
        in: 6s
        out: 9s
        transition: {kind: dissolve, length: 0.5s}
        effects: [{color: {exposure: 0.2}}]
  - name: titles
    kind: video
    clips:
      - id: title
        text: "Hello"
        at: 0.5s
        length: 2s
        style: {font: "DejaVu Sans:bold", size: 96, color: white}
  - name: music
    kind: audio
    clips: [{media: music, in: 0s, out: 6s, volume: -12dB}]
ops:                   # optional, applied in order
  - {op: layer.add, id: grade, from: 1s, to: 3s, effects: [{color: {saturation: 0}}]}
  - {op: range.cut, from: 2s, to: 2.5s}
captions: {file: captions.srt, size: 48, color: white, margin: 40, language: en, font: "DejaVu Sans"}
```

## Rules

- A time is written `2.5s` or `60f` (frames at `output.fps`). A bare number is an error.
- `in` and `out` are times in the source file. `out` is not included. A text or color clip has `length` instead.
- A clip with `at` starts at that time. A clip without `at` starts where the previous clip on its track ends. Two clips
  on one track may not overlap.
- Video tracks stack in file order. Gaps in the first video track are black, and gaps in later ones are transparent.
- A video clip plays its own sound unless it says `audio: false`. `volume` takes dB, such as `-3dB`.
- `seek: true` opens a long source near its start when checks show the same frames.
- `speed` is 0.1 to 16 with at most three decimals, or a list of `{at, value, ease}` keys for a ramp. An image, color or
  text clip takes no `speed`.
- A source whose size differs from `output.size` is scaled to fit inside it and centered.
- `transition` blends a clip with the previous one on its track over `length` (at most 60 s). `kind` is `dissolve`,
  `wipeleft`, `wiperight`, `wipeup`, `wipedown`, `slideleft`, `slideright`, `slideup`, `slidedown`, `circleopen`,
  `circleclose`, `fadeblack` or `fadewhite`. A clip with a transition takes no `at`.
- A parameter that is animatable takes a value or a list of `{at, value, ease}`. `at` is time from the clip's start.
  `ease` is `linear`, `in`, `out`, `in_out` or `hold`.
- Clip kinds: media (`media`, `in`, `out`), image (`media` PNG or JPEG, `length`), text (`text`, `length`, `style`),
  color (`color: "#202020"`, `length`).

## Effects

Each clip lists `effects` in the order they apply. `transform`: x, y, scale, rotate, anchor. `opacity`: value. `crop`:
w, h, x, y. `color`: exposure, contrast, saturation, gamma, temperature, mask. `curves`: master, red, green, blue as
`[in, out]` points from 0 to 1, mask. `lut`: file, mask. `fade_in` and `fade_out`: length. `chroma_key`: color,
similarity, softness, spill. `luma_key`: luma, tolerance, softness. `stabilize`: smoothing, zoom. `audio_eq`: bands of
type, freq, gain, q. `denoise`: strength, floor. A mask has `qualifier` (hue, sat, luma, soft), `window` (shape, x, y, w,
h, feather) and `invert`. `dalcy check` refuses combinations that cannot render and names the field.

A track of `kind: audio` may have `duck: {key: <track name>, amount: dB, attack: ms, release: ms}` to lower its sound
while the key track plays.

## Ops

- `range.cut` takes `from` and `to`. It removes that range from every track and closes the gap.
- `layer.add` takes `id`, `effects`, and optionally `from`, `to` and `rect: {x, y, w, h}`. It changes the picture of the
  range and leaves sound alone.

Ops are applied in order, each one to the result of the one before it, so its times are the program's at that step.
