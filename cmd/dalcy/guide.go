package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"reflect"
	"strings"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/inspect"
	"github.com/dalcyhq/dalcy/internal/project"
)

// guideFiles holds the prose topics. They are the only copy of the agent instructions; `dalcy guide` prints them.
//
//go:embed guide/*.md
var guideFiles embed.FS

// topic is one section of the guide. text returns its body.
type topic struct {
	name, summary string
	text          func() (string, error)
}

// guideTopics lists the topics in the order `dalcy guide` prints them.
func guideTopics() []topic {
	file := func(name string) func() (string, error) {
		return func() (string, error) {
			b, err := guideFiles.ReadFile("guide/" + name + ".md")
			return string(b), err
		}
	}
	return []topic{
		{"workflow", "the editing loop: look, check, preview, render, verify", withText(file("workflow"), reportText)},
		{"project", "the project file: an example, then every field, effect, transition kind and op", withText(file("project"), withText(schemaText, withText(codecsText, copyText)))},
		{"checks", "every check verify runs, then how to compare the sheet with the request", withText(withText(checksText, file("checks")), soundText)},
		{"commands", "every command with its flags", commandsText},
	}
}

// withText joins the output of two text sources.
func withText(first, second func() (string, error)) func() (string, error) {
	return func() (string, error) {
		a, err := first()
		if err != nil {
			return "", err
		}
		b, err := second()
		return a + "\n" + b, err
	}
}

// exitCodes lists the exit codes with their meaning, for the commands topic.
var exitCodes = []struct {
	code    int
	meaning string
}{
	{exitOK, "success"},
	{exitProject, "the request or the project has problems"},
	{exitFFmpeg, "ffmpeg or ffprobe is missing or failed"},
	{exitVerify, "a verify check failed"},
}

// reportText lists the files `render --report` writes, from the table the render code uses.
func reportText() (string, error) {
	var b strings.Builder
	b.WriteString("## Report files\n\n`dalcy render` writes only its output file unless you pass `--report`. With " +
		"`--report` it also writes these files, where <out> stands for the project's output file without its extension:\n\n")
	for _, f := range reportFiles {
		fmt.Fprintf(&b, "- `%s`: %s.\n", f.name, f.what)
	}
	b.WriteString("\nA render without `--report` leaves these files from an earlier render as they were, so they may " +
		"not match the new output. A render with `--range` or `--draft` takes no `--report`.\n")
	return b.String(), nil
}

// checksText lists the checks of a verify report from the table the checks are written against.
func checksText() (string, error) {
	var b strings.Builder
	b.WriteString("Each check below shows the status a problem gives it. A check marked " +
		"\"runs only with\" is absent from a report unless that setting is on. A render's report holds its checks in " +
		"the order below; a copy render's report has the order given under `copy_cut`.\n\n")
	for _, c := range inspect.Catalog() {
		fmt.Fprintf(&b, "- `%s` (%s)", c.Name, c.Status)
		if c.Needs != "" {
			fmt.Fprintf(&b, ", runs only with %s", c.Needs)
		}
		fmt.Fprintf(&b, ": reported when %s.\n", c.Problem)
	}
	return b.String(), nil
}

// soundText describes `dalcy sound` from the limits the command checks.
func soundText() (string, error) {
	return fmt.Sprintf("## Sound pictures\n\n"+
		"`dalcy sound --range A-B` draws two pictures of a span of sound and prints the level of each channel. The pictures "+
		"are for looking, to see where an EQ cut, a hum notch or a pan moved the energy. They are not a pass or fail check, "+
		"and `verify` does not read them.\n\n"+
		"- The waveform has one band per channel and draws the peak of the sound over time. It shows how the channels "+
		"differ and where loud parts fall, and it hides the level of a quiet bed under a loud peak.\n"+
		"- The spectrum shows frequency up the picture, from 0 Hz to `--top` (default %d Hz), time along it, and "+
		"loudness as color. A steady tone is a horizontal line, and a notch is a gap in a line. The top of the axis is "+
		"`--top`; the bottom is always 0 Hz.\n"+
		"- The levels are the peak and the RMS of each channel over the span, in dBFS (decibels under digital full "+
		"scale, so 0 is the loudest a file can hold). A channel at or under %g dBFS is reported as silent and not "+
		"measured, and a span that is silent in every channel gives `measured: false` with exit 0.\n"+
		"- Without a file the sound is the timeline's mix before `output.loudness` and `output.limiter`, so levels "+
		"differ from the render's by that gain. With a file it is that file's first audio stream, so run it on a "+
		"render to see what the render holds. A range in frames needs the project; a file takes seconds. In a file, time zero is the first sample of its audio "+
		"stream, which may be later than the start of its picture.\n"+
		"- The span is %g to %g seconds long and ends by %gs, and it must lie inside the sound. `--top` is %d to %d Hz. "+
		"A request outside these limits exits 1 before ffmpeg runs. A project or file with no sound exits 1.\n"+
		"- The pictures go to `.dalcy/preview/`, named by the range and `--top`. The command exits 1 rather than "+
		"replace a picture that exists, unless you pass `--force`.\n",
		inspect.SoundTopDefault, inspect.SoundSilentDB, inspect.SoundSpanMin, inspect.SoundSpanMax, inspect.SoundEndMax,
		inspect.SoundTopMin, inspect.SoundTopMax), nil
}

// smoothMeasuredMs is the time for one interpolated output frame at 960x540, measured on a 2 s source at speed 0.25
// (192 output frames in 16.4 s, CPUQuota 200%), rounded.
const smoothMeasuredMs = 85

// schemaText lists every field the project file takes. It reads the yaml tags of project.File, because the tags are
// the field list the loader accepts and no other table holds it; reflect is the only way to walk them.
func schemaText() (string, error) {
	var b strings.Builder
	b.WriteString("## Fields\n\nAn unknown field is an error. A name in a list item section is written as `[]`.\n\n")
	schemaStruct(&b, "", reflect.TypeFor[project.File]())
	b.WriteString("\n## Effects\n\nEach clip lists `effects`, one effect per item, applied in order.\n\n")
	for _, name := range project.EffectNames {
		fields := project.EffectFields(name)
		if len(fields) == 0 {
			fmt.Fprintf(&b, "- `%s`: a value or keyframes\n", name)
			continue
		}
		fmt.Fprintf(&b, "- `%s`: %s\n", name, backticked(fields))
	}
	fmt.Fprintf(&b, "\n`hum` `freq` is one of %s. `denoise` `method` is one of %s; the first is the default.\n",
		backticked(floatNames(project.HumFreqs)), backticked(project.DenoiseMethods))
	left, right := project.PanGains(project.PanLeft)
	fmt.Fprintf(&b, "\n`pan` runs from %d (left) to %d (right); 0 changes nothing. The side the sound is panned toward keeps its "+
		"level and the other side is lowered, so a pan of %d gives the left side gain %g and the right side gain %g.\n", project.PanLeft, project.PanRight,
		project.PanLeft, left, right)
	lo, hi := project.PitchSemitonesRange()
	lim := project.PitchLimits
	fmt.Fprintf(&b, "\n`pitch` `semitones` runs from %d to %d with up to 2 decimals; above 0 raises the voice. `keep: true` needs a "+
		"constant `speed` on the clip and plays it at that speed with the source's pitch; without it the pitch follows the speed like "+
		"tape, and `semitones` is added to that. A speed ramp keeps tape pitch. `pitch` needs an audio rate of at least %d Hz and "+
		"a clip whose speed is from %g to %g (a ramp's keys too), and works on at most %d seconds of sound. The sweep that sets these limits "+
		"used one fixture: a 0.3 s burst of a 440 Hz tone at amplitude 0.4, at 1 s in a 3 s clip. Over %d settings of it the measured "+
		"worst case was a start %g ms early or late of where the speed puts it and a peak %g to %g times the source's, and the sweep "+
		"fails above %g ms or outside %g to %g times. Other sound can differ: the pitch and speed change how loud a burst is, and "+
		"short, high or sharp sound is smeared more, so the figures are the fixture's only. "+
		"Sound near the top of the band can leave them: a speed-up without `keep` moves it past half the sample rate, so at 48 kHz "+
		"and speed 2 a 0.3 s %d Hz burst peaks at %g times the source's with `keep` and %g semitones, and at %g times with the "+
		"same speed and no pitch effect. "+
		"It gives "+
		"`%s` for a shift of 5 semitones and `%s` for `keep` at speed 1.5. It needs an FFmpeg built with the `rubberband` filter "+
		"(`ffmpeg -filters` lists it), and verify does not check the pitch of a clip with it.\n", lo, hi, lim.MinRate,
		lim.MinSpeed, lim.MaxSpeed, project.MaxPitchSeconds, lim.Settings, lim.MeasuredDelayMS, lim.MeasuredMinLevel,
		lim.MeasuredMaxLevel, lim.MaxDelayMS, lim.MinLevel, lim.MaxLevel,
		lim.HighBurstHz, lim.HighKeepLevel, lim.HighSemitones, lim.HighTapeLevel,
		compile.PitchFilter(1, (&project.Pitch{Semitones: 5}).Factor()), compile.PitchFilter(1.5, 1))
	var gives []string
	for _, m := range project.VideoDenoiseMethods {
		gives = append(gives, fmt.Sprintf("`%s` gives `%s`", m, compile.DenoiseChain(m, 0.5)))
	}
	fmt.Fprintf(&b, "\nThe `method` of `video_denoise` sets the filter. At `strength` 0.5, %s.\n", strings.Join(gives, " and "))
	fmt.Fprintf(&b, "\n`blur` `radius` is the Gaussian sigma in output pixels, 0 to %d, a value or keyframes, with at least one "+
		"value above 0; it gives `%s`. `sharpen` is constant: `amount` %g to %g, odd `size` %d to %d (default %d); it "+
		"gives `%s`. Both take `mask`, so `invert: true` on a window blurs or sharpens around it.\n",
		project.MaxBlur, compile.FocusFilter(project.Grade{Blur: project.Curve{{Value: 8}}}, 0),
		project.MinSharpenAmount, float64(project.MaxSharpenAmount), project.MinSharpenSize, project.MaxSharpenSize,
		project.DefaultSharpSize,
		compile.FocusFilter(project.Grade{Sharpen: &project.Sharpen{Amount: 1, Size: project.DefaultSharpSize}}, 0))
	fmt.Fprintf(&b, "\n`smooth: true` on a media clip fills the frames a slowed clip would repeat with frames the interpolator "+
		"makes from the two source frames around them, so a slow motion moves instead of stepping. `check` and the render "+
		"refuse it unless every one of these holds:\n")
	for _, rule := range project.SmoothRules {
		fmt.Fprintf(&b, "- %s: %s\n", rule.Name, rule.Limit)
	}
	fmt.Fprintf(&b, "\nThe picture's fitted size is measured by one scale of the file's first frame with the render's own filter, so "+
		"a source with a pixel aspect ratio or a rotation is measured as it is rendered. That is the size of every frame only "+
		"if the picture never changes: when one of the five measured members in the list below changes between frames of a "+
		"file, FFmpeg rebuilds its filters and counts frames again. A change of pixel aspect ratio did not lose frames in an "+
		"earlier run, and is compared anyway. In runs on real MP4 files whose frames changed at frame 48, a smooth clip ending "+
		"at frame 48 came out 81 frames for 80, a clip across the change rendered 50 of 96 frames, and a clip from the change "+
		"on rendered 0 of 48 (5 of 48 for the range change, which starts 2 frames early), the same for every measured member "+
		"below, and a plain clip behaves the same way. So `smooth` decodes every frame of the file, which is why the file may "+
		"have at most %d frames, compares every member below on every frame, and refuses the clip at the first change of any "+
		"of them that comes before %d frames past the clip's end. A change after that leaves the clip right in the runs. "+
		"The members, from FFmpeg's input-change check in fftools/ffmpeg_filter.c (`send_frame`: format, size, color space, "+
		"color range, chroma location, display matrix) and the rest of what a frame carries:\n", project.MaxSmoothScan, project.SmoothChangeMargin)
	for _, m := range ffmpeg.PictureMembers {
		how := "measured: a run changed it and the render lost frames"
		if !m.Measured {
			how = "refused as a precaution, not measured: no run lost frames from a change of it"
		}
		fmt.Fprintf(&b, "- %s: %s\n", m.Name, how)
	}
	fmt.Fprintf(&b, "\nThe filter is `%s`. It detects a cut "+
		"between two source frames by frame difference, at the `scd_threshold` in that text. In a run on a clip with a hard "+
		"cut at speed 0.5, the frame made between the last frame of one shot and the first of the next repeated the last "+
		"frame of the first shot; with detection off it was a blend of the two shots. A cut under the threshold is blended. "+
		"Time grows with output frames: one interpolated frame is made for every output frame, so a second of output is the "+
		"timeline's `fps` frames. On a 960x540 test clip each took about %d ms with 2 CPUs, and the cost scales with the "+
		"picture's pixels. A render that starts inside the clip, as `--chunks` does, makes the same frames as the whole "+
		"render. Interpolation guesses: in a frame of a test clip made this way, moving numerals were smeared and small fast "+
		"squares showed double edges. Fast motion and anything covered or uncovered between two source frames give such "+
		"artifacts. dalcy makes no promise of quality and `verify` does not measure it: look at a sheet or a still.\n",
		compile.SmoothFilter(24), smoothMeasuredMs)
	b.WriteString("\nA `compress` value is a number in this range, in dB for `threshold` and `makeup` and in ms for `attack` and " +
		"`release`. A clip's effect and a track's `compress` field take the same values:")
	var limits []string
	for _, l := range project.CompressLimits() {
		rule := fmt.Sprintf("default %g", l.Default)
		if l.Required {
			rule = "required"
		}
		limits = append(limits, fmt.Sprintf("`%s` %g to %g (%s)", l.Name, l.Lo, l.Hi, rule))
	}
	b.WriteString(" " + strings.Join(limits, "; ") + ".")
	fmt.Fprintf(&b, "\n\nA keyframe's `ease` is one of %s.\n\n", backticked(project.Easings()))
	for _, n := range []string{"keyframe", "audio_eq.band", "mask", "matte", "layer.matte", "mask.qualifier", "mask.window", "key.garbage", "follow", "balance.zone", "layer.color"} {
		fmt.Fprintf(&b, "- `%s` takes %s\n", n, backticked(project.NestedFields(n)))
	}
	fmt.Fprintf(&b, "\nThe `mask.window` fields that take keyframes, in whole pixels, are %s.\n", backticked(project.WindowKeyedFields()))
	fmt.Fprintf(&b, "\n`follow: {file, offset}` moves a `transform` or a window with a point that an outside tracker followed, "+
		"because dalcy does not track. `file` is JSON, `{\"points\": [{\"t\": 0, \"x\": 812.5, \"y\": 301}, ...]}`: `t` is seconds from the "+
		"clip's start, as the clip plays, and `x` and `y` are pixels of the output picture, so track the render of the clip's "+
		"span, not the source file. Points rise in time, 2 to %d of them, at least 2 within the clip, in a file of at most %d bytes, on a clip of at most %d frames. "+
		"Before the first point and after the last, the position holds. A `transform` with `follow` leaves out `x` and `y` and "+
		"moves the clip by how far the point has moved from its first frame, plus `offset` ([dx, dy] pixels). A window with `follow` "+
		"leaves out `x` and `y`, has a fixed `w` and `h`, and is centred on the point plus `offset`; the `mask`, `shape_mask` and "+
		"garbage windows all take it. The points become keys by dropping every frame that a straight line between its neighbours "+
		"holds to within %g px, and a track that needs more than %d keys is refused. Nothing checks that the point sits on the subject.\n",
		project.MaxTrackPoints, project.MaxTrackBytes, project.MaxTrackFrames, project.TrackTolerance, project.MaxTrackKeys)
	fmt.Fprintf(&b, "\nThe `garbage` field of `chroma_key` and `luma_key` is a garbage matte: a window, placed like a `mask` window, "+
		"whose outside the key clears. `invert: true` clears the inside instead. Its fields that take keyframes are the "+
		"window's, %s; `feather` softens the edge inside the window. On a 1920x1080 picture, a rectangle at x 480, y 0, 960 by 1080 gives `%s`, which runs after the key's own "+
		"filters and sets the alpha. The window must have a size and lie inside the output picture.\n",
		backticked(project.WindowKeyedFields()), compile.GarbageFilter(&project.Timeline{Width: 1920, Height: 1080, FPS: 25}, &project.Mask{
			Window: &project.Window{X: project.Curve{{Value: 480}}, Y: project.Curve{{Value: 0}}, W: project.Curve{{Value: 960}},
				H: project.Curve{{Value: 1080}}}}, 0))
	fmt.Fprintf(&b, "\n`shape_mask` cuts a clip's own picture to a window and shows the layers below elsewhere. It works on a video "+
		"file on an upper track, takes the fields of `key.garbage` (so `invert: true` cuts the inside out), and not together with "+
		"a key. The window moves with the keys of %s, counted in the clip's frames, so `ellipse` with keys on `w` and `h` is a "+
		"growing circle. It runs after the clip's grades and before the bars, with the same filter as the garbage matte, "+
		"`%s` for a 960 by 1080 rectangle at x 480 on a 1920x1080 picture.\n",
		backticked(project.WindowKeyedFields()), compile.GarbageFilter(&project.Timeline{Width: 1920, Height: 1080, FPS: 25},
			&project.Mask{Window: &project.Window{X: project.Curve{{Value: 480}}, Y: project.Curve{{Value: 0}},
				W: project.Curve{{Value: 960}}, H: project.Curve{{Value: 1080}}}}, 0))
	fmt.Fprintf(&b, "\nA matte file does what dalcy cannot do: an outside model that cuts out a subject writes a video of it, and "+
		"`matte: {file: person.mp4}` makes that video the mask. It replaces `window` and `qualifier` in a `mask` of a grade "+
		"(so `color: {exposure: 0.4, mask: {matte: {file: person.mp4}}}` brightens only the person), and it replaces the "+
		"window of a `shape_mask`, which `invert: true` swaps in both. White shows the effect or the picture and black "+
		"does not. The video's brightness is the matte, in the range the file says it is coded in; its alpha is ignored. "+
		"The matte is in the clip's fitted picture, the picture after the clip is scaled to the output and before any bars: "+
		"make it from a render of the clip, not from the output with bars, since dalcy scales the file to that picture "+
		"and does not place it. Frame 0 of the file is the clip's first frame as it plays, so a speed change or a cut "+
		"does not shift it, and the file is resampled to the project's frame rate, so it must have a constant frame rate of its own. "+
		"A matte made from the clip's media file, such as one of `dalcy detect`, needs `source`, the time in that file that frame 0 of the "+
		"matte belongs to: `matte: {file: face.mkv, source: 12.5s}`. `dalcy detect` reports it as `matte_source`. The matte then follows the "+
		"source frames through a new `in` or `out`, a split and a `speed`, and dalcy refuses a clip that shows a source frame "+
		"outside the matte. In a Matroska file whose first frame does not start at 0, times rounded to milliseconds can put the matte one "+
		"source frame off, so make the mask a little larger around the face, with a higher `--matte-padding`. Without `source`, a new `in`, a split or a `speed` shifts such a matte against the picture. The file must have the clip's shape "+
		"within %g%%, at least the frames that the clip shows, at most %d pixels a frame, %d bytes, and a clip of at most %d "+
		"frames. A matte stands alone in its mask. "+
		"A layer effect's mask takes a matte too, in the output picture, and frame 0 of the file is the layer's first frame. "+
		"For a layer over a clip with a constant `speed`, make the matte from the clip's source at normal speed and give the matte the same "+
		"`speed`: `mosaic: {size: 24, mask: {matte: {file: face.mkv, speed: 1.25}}}`. The matte then skips or repeats the "+
		"same frames as the clip. If the matte starts later in the clip than its `in`, `from` says how much later, in source time, and the layer "+
		"starts at the first frame that shows that source frame or a later one: with speed 1.25 and `from: 10f`, 8 frames after the clip. "+
		"dalcy does not compare the matte's speed with the clip's. The chain that reads it is "+
		"`%s`. `verify` runs the `%s` check.\n",
		project.MatteAspect*100, project.MaxMattePixels, int64(project.MaxMatteBytes), project.MaxMatteFrames,
		compile.MatteChain(&project.Timeline{Width: 1920, Height: 1080, FPS: 25}, &project.Mask{Matte: &project.Matte{File: "person.mp4", Range: "tv"}}, 0, 120),
		inspect.CheckMatte)
	fmt.Fprintf(&b, "\n## Title style\n\nA text clip's `style` takes the fields above. Sizes are in output pixels. "+
		"`outline.width` is 1 to %d. `shadow.x` and `shadow.y` are -%d to %d, not both 0. `box.padding` is 0 to %d "+
		"(default %d). `margin` is 0 to %d, the gap from the picture edge. The three colors take `#RRGGBB`, "+
		"`#RRGGBBAA`, `white` or `black` (default %s). `position` is a vertical word (%s), `-`, then a horizontal "+
		"word (%s); the default is `%s`. The outline, shadow and box are part of the title layer, so a grade effect "+
		"on the clip changes them with the letters.\n",
		project.MaxOutline, project.MaxShadow, project.MaxShadow, project.MaxBoxPadding, project.DefaultBoxPadding,
		project.MaxMargin, project.DefaultDecorColor, backticked(project.PositionVertical),
		backticked(project.PositionHorizontal), project.DefaultPosition)
	barLook := project.TitleLook{Vertical: "bottom", Horizontal: "left", Margin: 60, Bar: &project.TitleBar{Width: 900, Height: 150}}
	bx, by, bw, bh := barLook.BarRect(1920, 1080)
	fmt.Fprintf(&b, "\nA title's `style.bar` is a rectangle of a set size with the letters inside it, for a lower third: "+
		"`height` is required, 1 to the picture height. `width` is 1 to the picture width, and the "+
		"picture width if left out. `padding` is 0 to %d (default %d), the gap from the bar's left or right edge to "+
		"the letters. `color` is read as above. `position` and `margin` place the bar, and the letters are centred "+
		"between its top and bottom and aligned to the same horizontal word. A bar and a `box` cannot be on one "+
		"title, and a title needs text to have a bar. On a 1920x1080 picture, `position: bottom-left`, `margin: 60`, "+
		"width 900 and height 150 give the bar x %d, y %d, %d by %d.\n",
		project.MaxBarPadding, project.DefaultBarPadding, bx, by, bw, bh)
	var renamed, baseOnly, paints []string
	for _, k := range project.TransitionTable() {
		if k.PaintsClear {
			paints = append(paints, k.Name)
		}
		if k.BaseOnly && !k.Custom {
			baseOnly = append(baseOnly, k.Name)
		}
		if k.Name != k.XFade {
			renamed = append(renamed, fmt.Sprintf("`%s` is FFmpeg's `%s`", k.Name, k.XFade))
		}
	}
	fmt.Fprintf(&b, "\n## Transition kinds\n\n%s\n\nEvery kind is the FFmpeg `xfade` transition of the same name, except that %s. "+
		"A kind has no settings beyond its name and the `length`, except `custom`, which also takes `expr` (see below). %s paint opaque black where a clip is clear, so "+
		"they are refused on a video track above the first, and an audio track takes any kind. %s paint their colour over a fully transparent base on a track above "+
		"the first, so a clear clip there is not clear during the blend.\n\n## Ops\n\n%s\n\n## Track kinds\n\n%s\n",
		backticked(project.TransitionKinds()), strings.Join(renamed, " and "), backticked(baseOnly), backticked(paints), backticked(project.OpNames),
		backticked([]string{project.KindVideo, project.KindAudio}))
	var funcs []string
	for _, f := range project.ExprFuncs {
		funcs = append(funcs, fmt.Sprintf("`%s` (%d)", f.Name, f.Args))
	}
	fmt.Fprintf(&b, "\n## Custom transition\n\n`transition: {kind: custom, length: 1s, expr: \"if(lt(X/W, 1-P), B, A)\"}` blends the clip with the "+
		"previous one by a formula that FFmpeg's `xfade` evaluates for every pixel of every plane. The formula has numbers up to %g, the variables %s, "+
		"`+ - * /`, brackets, and the functions %s with their number of arguments. `P` is 1 on the first frame of the blend and falls by 1/N per frame over its N frames, so `1-P` is how far the blend has gone (measured on a five-frame blend, luma of `P*200+20`: 220, 180, 140, 99, 59); `A` and `B` are the "+
		"pixel of the previous and of the new clip in the plane being computed, from 0 to %d; `X`, `Y`, `W` and `H` are the column, row, "+
		"width and height, `PLANE` is 0 for luma, 1 and 2 for the colour planes. `/` takes only `W`, `H` or a number of at least 1 on its "+
		"right, so the formula never divides by zero and never gives a value that is not a number. A formula is at most %d characters, "+
		"nested %d deep, and has at most %d parts, and is refused otherwise, as is anything else, before FFmpeg runs. The result is "+
		"clamped to 0..%d. Measured with two 64x48 solid-colour 4:2:0 inputs on FFmpeg 9.1: `X`, `Y`, `W` and `H` count in luma pixels in "+
		"every plane, so `X/W` and `Y/H` give the same picture in all planes. Given a 10-bit picture directly, `xfade` scales `A` and `B` to 0..1023, "+
		"but dalcy gives it 8-bit pictures: a 320x180 `testsrc2` clip as 10-bit and as 8-bit, through the same formula, gave "+
		"renders at least 42 dB PSNR alike in every plane. A custom transition is refused on a video track above the first: there the picture is premultiplied "+
		"by alpha and the formula would act on colour and alpha separately, so the result would not be exact. The check validates the "+
		"formula and does not measure the picture.\n",
		project.MaxExprNumber, backticked(project.ExprVars), strings.Join(funcs, ", "), project.ExprValueMax,
		project.MaxExprLength, project.MaxExprDepth, project.MaxExprNodes, project.ExprValueMax)
	var modes []string
	for _, m := range project.BlendModes[1:] {
		modes = append(modes, fmt.Sprintf("`%s` (`%s`)", m.Name, m.Filter))
	}
	fmt.Fprintf(&b, "\n## Blend modes\n\nA video track above the first takes `blend`, one of %s; `normal` is the default. "+
		"The track's picture is mixed with everything below it in RGB by the FFmpeg `blend` mode in brackets, and the "+
		"track's alpha says how much shows, so `opacity`, fades and gaps work as they do for a normal track. The formulas "+
		"are FFmpeg's, not another editor's. The step is `%s`. `verify` runs the `%s` check.\n",
		strings.Join(modes, ", "), strings.Join(compile.BlendChains("a", "b", "c", "screen"), "; "), inspect.CheckBlend)
	return b.String(), nil
}

// codecsText lists the output codecs and containers from the codec tables the loader and compiler use.
func codecsText() (string, error) {
	var b strings.Builder
	b.WriteString("`render --draft` writes `.dalcy/preview/draft.mp4` (or a range-named MP4) with software H.264, `yuv420p`, " +
		"AAC at 48 kHz, and MP4 faststart. It ignores the project's video codec, profile, hardware encoder, audio codec, " +
		"audio bitrate, sample rate, and output extension. H.264 and H.265 projects keep their configured CRF, capped at " +
		"51; other codecs use H.264's default CRF. Drafts use H.264's `ultrafast` preset. Full renders use the project settings.\n\n")
	fmt.Fprintf(&b, "## Output codecs\n\n`output.video.codec` is one of these (default `%s`). A lower `crf` is better "+
		"quality and a bigger file; the same `crf` gives a different size on each encoder.\n\n", project.DefaultVideoCodec)
	for _, c := range project.VideoCodecs {
		join := "no"
		if c.ChunkJoin {
			join = "yes"
		}
		if len(c.Profiles) > 0 {
			fmt.Fprintf(&b, "- `%s` (ffmpeg %s): `profile` is one of %s (default `%s`); it has no `crf` or `preset`. "+
				"%s. Picture size: %s. `--chunks`: no.\n", c.Name, c.Encoder, backticked(c.ProfileNames()), c.DefaultProfile,
				profileFormats(&c), minSize(&c))
			continue
		}
		fmt.Fprintf(&b, "- `%s` (ffmpeg %s): `crf` 0 to %d, default %d. `preset` (%s) is one of %s, default `%s`. "+
			"`--chunks`: %s.\n", c.Name, c.Encoder, c.CRFMax, c.DefaultCRF, c.PresetScale,
			backticked(c.Presets), c.DefaultPreset, join)
	}
	b.WriteString(nvencText())
	fmt.Fprintf(&b, "\n`output.audio.codec` is one of these (default `%s`):\n\n", project.DefaultAudioCodec)
	for _, c := range project.AudioCodecs {
		rates := make([]string, len(c.Rates))
		for i, r := range c.Rates {
			rates[i] = fmt.Sprint(r)
		}
		if c.Lossless() {
			fmt.Fprintf(&b, "- `%s` (ffmpeg %s): no `bitrate`, %d bytes a sample; `audio_rate` one of %s.\n", c.Name, c.Encoder,
				c.SampleBytes, backticked(rates))
			continue
		}
		fmt.Fprintf(&b, "- `%s` (ffmpeg %s): `bitrate` default %s; `audio_rate` one of %s.\n", c.Name, c.Encoder,
			c.DefaultBitrate, backticked(rates))
	}
	fmt.Fprintf(&b, "\nThe mix is %s. A rate the codec does not take is refused when the project loads.\n", project.MixLayout)
	b.WriteString("\nThe extension of `output.file` picks the container:\n\n")
	for _, c := range project.Containers {
		fmt.Fprintf(&b, "- `.%s` holds video %s and sound %s.\n", c.Ext, backticked(c.Video), backticked(c.Audio))
	}
	b.WriteString("\nWith `--chunks` the picture is joined from video parts and the sound from one temporary file, and a sound codec joins only into the containers listed (a part of another container is refused before any part is rendered):\n\n")
	for _, c := range project.AudioCodecs {
		if c.NoChunks != "" {
			fmt.Fprintf(&b, "- With `%s` sound, `--chunks` is refused: %s.\n", c.Name, c.NoChunks)
			continue
		}
		exts := make([]string, len(c.ChunkJoins))
		for i, e := range c.ChunkJoins {
			exts[i] = "." + e
		}
		fmt.Fprintf(&b, "- With `%s` sound, `--chunks` joins into %s (temporary sound file `%s`).\n", c.Name, backticked(exts), c.ChunkSound)
	}
	dnxhr, _ := project.LookupVideo("dnxhr")
	aac, _ := project.LookupAudio("aac")
	opus, _ := project.LookupAudio("opus")
	fmt.Fprintf(&b, "\nA render with an edit or archive codec (%s) is refused when the project loads if an upper bound of its size passes %s. "+
		"The bound is not a prediction; real files are smaller. It is %d times each frame's size, taken as the larger of the profile's "+
		"least frame size and its largest size per pixel (both the worst measured from noise and a solid color), plus %d bytes a "+
		"frame for the container and %d more for dnxhr, which rounds a frame up to 4096 bytes; plus the sound: PCM at its sample "+
		"size plus %d%%, AAC at %d times %d kb/s a channel and Opus at %d times %d kb/s a channel (the most each encoder wrote); plus "+
		"%d bytes for the file. Measured with %s. Only the profiles listed here were measured.\n",
		strings.Join(project.EditCodecNames(), ", "), gibibytes(project.MaxEditFileBytes), project.EstimateSafety,
		project.FrameOverheadBytes, dnxhr.FrameSlack, project.PCMOverheadPermille/10, project.EstimateSafety, aac.MaxKbpsPerChannel,
		project.EstimateSafety, opus.MaxKbpsPerChannel, project.FileOverheadBytes, project.EditMeasured)
	fmt.Fprintf(&b, "\nAny other extension takes only `%s` with `%s`.\n", project.DefaultVideoCodec, project.DefaultAudioCodec)
	return b.String(), nil
}

// nvencRun is one measured render: size and SSIM against a lossless render of the same shot.
type nvencRun struct {
	label string
	bytes int
	ssim  float64
}

// nvencFixture names what nvencRuns measured. The shot is 4.1 s of "Tears of Steel" (Blender Foundation, CC BY 3.0)
// rendered at 1920x800 and 24 fps, on an RTX 4070 SUPER with the pinned FFmpeg's NVENC.
const nvencFixture = `"Tears of Steel" ship shot, 1920x800, 24 fps, 4 s, on an RTX 4070 SUPER`

var nvencRuns = []nvencRun{
	{"h264 software crf 18 medium", 2670151, 0.992379}, {"h264 nvenc crf 22 p5", 2794361, 0.991931},
	{"h265 software crf 22 medium", 1251856, 0.987617}, {"h265 nvenc crf 27 p5", 1258560, 0.985836},
}

// nvencText describes `output.video.hardware` from the codec tables.
func nvencText() string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n`output.video.hardware: %s` encodes on an NVIDIA GPU. It needs the codec to have an NVENC encoder:\n\n",
		project.HardwareNVENC)
	for _, c := range project.VideoCodecs {
		h := c.NVENC
		if h == nil {
			continue
		}
		size := "No size limit in the table; the machine check decides"
		if h.MaxWidth > 0 {
			size = fmt.Sprintf("Picture size %dx%d to %dx%d", h.MinWidth, h.MinHeight, h.MaxWidth, h.MaxHeight)
		}
		fmt.Fprintf(&b, "- `%s` (ffmpeg %s): `crf` is the constant quality value, 1 to %d, default %d. `preset` is one of %s, "+
			"default `%s`. %s.\n", c.Name, h.Encoder, h.CQMax, h.DefaultCQ, backticked(h.Presets), h.DefaultPreset, size)
	}
	b.WriteString("\nFull `check` and `render` first encode one picture at the size the render encodes and refuse with the reason when the " +
		"encoder cannot open. Whether an encoder opens depends on the machine, driver and ffmpeg build, so " +
		"listing in `ffmpeg -encoders` proves nothing. Full renders never fall back to software: remove `hardware` " +
		"to encode in software. `--chunks` and `output.copy` are refused with `hardware`, and so is a codec with no NVENC " +
		"encoder. Draft renders always use software H.264 and do not check the project's hardware encoder. `verify` cannot tell hardware from software output.\n")
	fmt.Fprintf(&b, "\nThe same `crf` gives a different size on NVENC, so the defaults were picked from measured renders of the %s "+
		"(size and SSIM against a lossless render):\n\n", nvencFixture)
	for _, r := range nvencRuns {
		fmt.Fprintf(&b, "- %s: %.2f MB, SSIM %.4f.\n", r.label, float64(r.bytes)/1e6, r.ssim)
	}
	b.WriteString("\nThe `av1` default is not measured. On that GPU (driver 610.88, WSL2) on 2026-12-10, `av1_nvenc` " +
		"first failed to open (\"No capable devices found\"), then opened later the same day with ffmpeg " +
		"n9.1-16-gc287508: a 96-frame render passed `verify`.\n")
	return b.String()
}

// profileFormats lists each profile's pixel format and size per pixel, as written and as ffprobe reports it.
func profileFormats(c *project.VideoCodec) string {
	var parts []string
	for _, p := range c.Profiles {
		probe := p.ProbePixFmt
		if probe != p.PixFmt {
			probe = p.PixFmt + " written, " + probe + " read"
		}
		parts = append(parts, fmt.Sprintf("`%s` %s (ffprobe %q, up to %.2f bytes a pixel, at least %d bytes a frame)", p.Name, probe, p.ProbeProfile, float64(p.MilliBytesPerPixel)/1000, p.FrameFloorBytes))
	}
	return "Profiles: " + strings.Join(parts, "; ")
}

func minSize(c *project.VideoCodec) string {
	if c.MinWidth == 0 {
		return "any even size"
	}
	return fmt.Sprintf("at least %dx%d", c.MinWidth, c.MinHeight)
}

func gibibytes(n uint64) string { return fmt.Sprintf("%d GiB", n>>30) }

func floatNames(v []float64) []string {
	out := make([]string, len(v))
	for i, f := range v {
		out[i] = fmt.Sprint(f)
	}
	return out
}

func backticked(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = "`" + n + "`"
	}
	return strings.Join(quoted, ", ")
}

// schemaStruct writes the fields of struct type t, then those of the structs inside it.
func schemaStruct(b *strings.Builder, path string, t reflect.Type) {
	type nested struct {
		path string
		t    reflect.Type
	}
	var inner []nested
	title := path
	if title == "" {
		title = "(top level)"
	}
	fmt.Fprintf(b, "### %s\n\n", title)
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if name == "" || name == "-" {
			continue
		}
		elem, kind := f.Type, ""
		for elem.Kind() == reflect.Pointer || elem.Kind() == reflect.Slice || elem.Kind() == reflect.Map {
			switch elem.Kind() {
			case reflect.Slice:
				kind += "list of "
			case reflect.Map:
				kind += "map of "
			}
			elem = elem.Elem()
		}
		switch elem.Kind() {
		case reflect.Struct:
			sub := name
			if path != "" {
				sub = path + "." + name
			}
			if strings.HasSuffix(kind, "list of ") {
				sub += "[]"
			}
			kind += "mapping, see " + sub
			inner = append(inner, nested{sub, elem})
		case reflect.Interface:
			kind += "value or list"
		case reflect.Float32, reflect.Float64:
			kind += "number"
		case reflect.Int, reflect.Int64:
			kind += "integer"
		default:
			kind += elem.Kind().String()
		}
		fmt.Fprintf(b, "- `%s`: %s\n", name, kind)
	}
	b.WriteString("\n")
	for _, n := range inner {
		schemaStruct(b, n.path, n.t)
	}
}

// commandsText describes every command from the commands table and the flags each one registers.
func commandsText() (string, error) {
	var b strings.Builder
	b.WriteString("Exit codes:\n\n")
	for _, e := range exitCodes {
		fmt.Fprintf(&b, "- `%d`: %s\n", e.code, e.meaning)
	}
	b.WriteString("\n")
	for _, c := range commands {
		fmt.Fprintf(&b, "## %s\n\n", c.name)
		for line := range strings.SplitSeq(c.synopsis, "\n") {
			fmt.Fprintf(&b, "    %s\n", line)
		}
		b.WriteString("\n")
		(&app{}).newFlags(c.name).VisitAll(func(f *flag.Flag) {
			if _, refused := refusedPlan[c.name]; refused && f.Name == "plan" {
				return
			}
			dash := "--"
			if len(f.Name) == 1 {
				dash = "-"
			}
			fmt.Fprintf(&b, "- `%s%s`: %s", dash, f.Name, f.Usage)
			if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" {
				fmt.Fprintf(&b, " (default %s)", f.DefValue)
			}
			b.WriteString("\n")
		})
		b.WriteString("\n")
	}
	return b.String(), nil
}

// guide prints the named topics, or all of them, or with --list the topic names.
func (a *app) guide(names []string) int {
	topics := guideTopics()
	if a.list {
		for _, t := range topics {
			fmt.Fprintf(a.stdout, "%s\t%s\n", t.name, t.summary)
		}
		return exitOK
	}
	var chosen []topic
	for _, name := range names {
		i := indexOfTopic(topics, name)
		if i < 0 {
			valid := make([]string, len(topics))
			for j, t := range topics {
				valid[j] = t.name
			}
			return a.fail(exitProject, "usage", fmt.Errorf("unknown topic %q; use %s", name, strings.Join(valid, ", ")))
		}
		chosen = append(chosen, topics[i])
	}
	if len(chosen) == 0 {
		chosen = topics
	}
	for i, t := range chosen {
		body, err := t.text()
		if err != nil {
			return a.fail(exitProject, "guide", errors.New("cannot read topic "+t.name+": "+err.Error()))
		}
		if i > 0 {
			fmt.Fprintln(a.stdout)
		}
		fmt.Fprintf(a.stdout, "# %s\n\n%s", t.name, strings.TrimRight(body, "\n")+"\n")
	}
	return exitOK
}

func indexOfTopic(topics []topic, name string) int {
	for i, t := range topics {
		if t.name == name {
			return i
		}
	}
	return -1
}
