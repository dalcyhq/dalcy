The project file is YAML. This example is checked by `dalcy check` in the test suite, so its syntax is current. A time is
written with a unit, as in the example. The fields, effects, transition kinds and ops follow it, printed from the loader's
own tables.

```yaml
dalcy: 1
output:
  file: out.mp4
  size: 320x180
  fps: 24
media:
  clip: clip.mp4
  music: music.m4a
tracks:
  - name: main
    kind: video
    clips:
      - {id: a, media: clip, in: 0s, out: 2s}
      - id: b
        media: clip
        in: 1s
        out: 3s
        transition: {kind: dissolve, length: 0.5s}
        effects: [{color: {exposure: 0.2}}]
  - name: titles
    kind: video
    clips:
      - id: title
        text: "Hello"
        at: 0.5s
        length: 1.5s
        style: {size: 24, color: white}
        effects:
          - opacity: [{at: 0s, value: 0}, {at: 0.5s, value: 1}]
  - name: music
    kind: audio
    clips: [{media: music, in: 0s, out: 3s, volume: -12dB}]
ops:
  - {op: layer.add, id: grade, from: 1s, to: 2s, effects: [{color: {saturation: 0}}]}
  - {op: range.cut, from: 2s, to: 2.5s}
```

## Rules that hold for every project

- A clip with a start time of its own is placed there. A clip without one follows the previous clip on its track.
- Video tracks stack in file order: the first is the bottom. Gaps in the first video track are black and gaps in later
  ones are transparent.
- A video clip plays its own sound unless it turns it off.
- Ops apply in order, each to the program the one before it left, so an op's times are the program's at that step.
- `dalcy check` refuses a combination that cannot render and names the field. Read its message before you guess.
