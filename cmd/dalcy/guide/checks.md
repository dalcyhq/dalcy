A full `dalcy render` runs these checks and writes them to `<output>.verify.json`. Each check has a `name`, a `status`
(`pass`, `warn` or `fail`) and a `message`. A `fail` makes `render` and `verify` exit 3. A `warn` does not, and you must
still report or fix it.

| Check | Fails or warns when |
|---|---|
| `video_length` | The video length differs from the timeline's picture length by more than 1 frame (fail). |
| `audio_length` | The audio length differs from the mix length by more than 1 frame plus 21 ms (fail). |
| `frame_count` | The decoded frame count differs from the timeline's frame count (fail). |
| `format` | The size, frame rate or a codec differs from `output` (fail). |
| `black` | A black range of 0.5 s or more lies where a media clip is visible (warn). |
| `silence` | A silent range of 0.5 s or more lies where the clip's source is audible (warn). |
| `cuts` | No cut is detected within 1 frame of a hard cut between two different media files on the first track (warn). |
| `loudness` | `output.loudness` is set and the result is more than 1 LU away (fail). |
| `true_peak` | The true peak is above -1 dBTP when `output.loudness` is set (fail). Set `output.limiter: true` to hold it. |
| `key_coverage` | A `chroma_key` or `luma_key` clears under 2% or over 98% of the picture (warn). |

## Looking at the sheet

`<output>.sheet.png` shows frames of the rendered file. Open it and compare it with the request. Check that each shot
is the one you chose, that titles and keyed layers are where you placed them, and that a cut does not land inside a
sentence or on a blink. A render can pass every check above and still show the wrong shot.

Use `dalcy still --at T` for a closer look at one frame, `dalcy scope --at T` for its levels, and `dalcy measure <file>`
for loudness, silence, black frames and cuts as numbers.
