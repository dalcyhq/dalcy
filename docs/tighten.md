# Tightening a clip

`dalcy tighten --clip ID` makes an edit plan for a clip with source audio. It trims silences of at least 0.75 seconds
below −40 dB, keeping 0.12 seconds at each end. Both times refer to playback, including any change in speed. Use `--min` and `--noise`
to adjust detection. With `--language en` (the default) or `--language ja`, pass a Whisper model with `--model`
or set `DALCY_WHISPER_MODEL`. Languages without a filler list get silence trimming and need no model.

The English speech sample preserved fillers as timed words. The Japanese sample combined a filler and ordinary
speech in one timed sentence. Tighten matches whole timed entries against the language's filler list and gives
their edges room. It also transcribes short sounds bounded by quiet and matches the whole result against the same
list. Quiet on either side supplies the cut timing even when a Whisper entry covers a sentence. A language can
reuse both methods by adding a filler list. Tighten can miss fillers spoken inside a sentence when Whisper omits
their timing and there is no quiet around them. It can also mistake a standalone interjection for a filler.

Tighten maps the cuts from the clip's source through its trim, speed and existing cuts into the current program.
Each removal uses a `range.cut` in the plan. The cuts run from the end of the program toward the beginning, so
removing one of those operations leaves the earlier times in the batch valid. A range cut removes picture and
sound across all tracks for that time. Preview the plan and listen around the joins before applying it. Tighten before
generating captions so the cues use the shortened program times. A caption file with cues past the new end
causes plan validation to fail.
