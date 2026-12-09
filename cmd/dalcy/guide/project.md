The project file is YAML. A test runs `dalcy check` on this example, so its syntax is current. The fields, effects,
transition kinds and ops follow it, printed from the loader's own tables.

```yaml
version: 1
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
