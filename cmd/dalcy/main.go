// Command dalcy is a video editor that an agent drives: the agent writes a project file, and dalcy checks the file,
// renders it with ffmpeg and checks the render.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/inspect"
	"github.com/dalcyhq/dalcy/internal/project"
)

// Exit codes.
const (
	exitOK      = 0
	exitProject = 1 // the request or the project has problems
	exitFFmpeg  = 2 // ffmpeg or ffprobe is missing or failed
	exitVerify  = 3 // a verify check failed
)

// command is one subcommand: its name and the usage lines that `dalcy help` and `dalcy guide commands` print.
type command struct {
	name     string
	synopsis string
}

// commands lists every subcommand in the order the help text shows them. run, the help text and guide read this table.
var commands = []command{
	{"probe", "dalcy probe [--json] <file>..."},
	{"check", "dalcy check [-p project] [--dir DIR | --plan ID] [--draft] [--json]"},
	{"render", "dalcy render [-p project] [--plan ID] [-o FILE] [--range A-B] [--draft] [--chunks N [--jobs J]] [--report] [--full-decode] [--json]"},
	{"graph", "dalcy graph [-p project] [--plan ID] [--draft-ranges A-B,...] [--full-decode] [--json]"},
	{"still", "dalcy still --at T [-p project] [--plan ID] [--full-decode] [--json]"},
	{"sheet", "dalcy sheet [-p project] [--plan ID] [--full-decode] [--json] [<file>]"},
	{"scope", "dalcy scope --at T [-p project] [--plan ID] [--json]"},
	{"sound", "dalcy sound --range A-B [--top HZ] [--force] [-p project] [--plan ID] [--json] [<file>]"},
	{"measure", "dalcy measure [-p project] [--json] <file>"},
	{"verify", "dalcy verify [-p project] [--json] <file>"},
	{"scenes", "dalcy scenes [--threshold N] [-p project] [--json] <file>"},
	{"silence", "dalcy silence [--noise DB] [--min SECONDS] [-p project] [--json] <file>"},
	{"tighten", "dalcy tighten --clip ID [--min SECONDS] [--noise DB] [--model FILE] [--language CODE] [-p project] [--json]"},
	{"level", "dalcy level --clip ID [--water-horizon] [-p project] [--json]"},
	{"transcribe", "dalcy transcribe [--model FILE] [--language CODE] [-p project] [--json] <file>"},
	{"detect", "dalcy detect --from T --to T [--every SECONDS] [--min SECONDS] --model XML [--classes NAME:ID,...] [--format coco6|ssd7] [--matte-out FILE] [--matte-padding FRACTION] [--matte-every SECONDS] [--matte-track-peak SCORE] [--matte-track-support SCORE] [-p project] [--json] <file>"},
	{"init", "dalcy init [--force] [--size WxH] [-o FILE] [dir [file...]] [--json]"},
	{"captions", "dalcy captions [--model FILE] [--language CODE] [-o FILE] [-p project] [--json]\n" +
		"dalcy captions import [-o FILE] [-p project] [--json] <file.srt|file.vtt>"},
	{"edit", "dalcy edit plan --base REVISION --ops FILE [--replace] [--before-cuts] [-p project] [--json]\n" +
		"dalcy edit plan --base REVISION --candidate FILE [-p project] [--json]\n" +
		"dalcy edit apply --plan ID [-p project] [--json]"},
	{"export", "dalcy export otio [-o FILE] [--force] [-p project] [--plan ID] [--json]"},
	{"guide", "dalcy guide [--list] [topic...]"},
}

// usage is the help text.
var usage = buildUsage()

func buildUsage() string {
	var b strings.Builder
	b.WriteString("usage:\n")
	for _, c := range commands {
		for _, line := range strings.Split(c.synopsis, "\n") {
			b.WriteString("  ")
			b.WriteString(line)
			b.WriteString("\n")
		}
	}
	b.WriteString(`
A clip with seek: true opens its file near its start when checks show the same frames, for a source of one frame format
and constant rate. The sampling check is a safeguard, not proof; on sources whose format changes mid-file it can miss a
short flash, so leave seek off for them.

The project file is ` + project.DefaultFile + ` in the current directory unless -p names another.
An agent that edits video with dalcy runs "dalcy guide" for its instructions.
`)
	return b.String()
}

// refusedPlan lists the commands that read the --plan flag only to refuse it, with the reason. The guide leaves the
// flag out of their entries.
var refusedPlan = map[string]string{
	"captions": "captions writes beside the project, so it takes no --plan",
	"tighten":  "tighten makes a new edit plan from the project, so it takes no --plan",
	"level":    "level makes a new edit plan from the project, so it takes no --plan",
}

// commandNames returns the names in the commands table.
func commandNames() []string {
	names := make([]string, len(commands))
	for i, c := range commands {
		names[i] = c.name
	}
	return names
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// app is one command invocation.
type app struct {
	stdout io.Writer
	stderr io.Writer
	json   bool
	// project is the project file named with -p.
	project string
	// span and draft are render's --range and --draft.
	span  string
	draft bool
	// draftRanges is graph's --draft-ranges.
	draftRanges string
	// chunks and jobs are render's --chunks and --jobs.
	chunks, jobs int
	// report is render's --report: write the verify report, the sheet and the script.
	withReport bool
	// renderOutput is render's -o: the file a full render writes in place of the project's output.file.
	renderOutput string
	// prober reads media files; load sets it.
	prober *ffmpeg.Prober
	// fullDecode is --full-decode of render, graph, still and sheet.
	fullDecode bool
	// at is still's --at.
	at string
	// threshold, noise, minSilence and model are the flags of scenes, silence, transcribe and detect.
	threshold, noise, minSilence                 float64
	model, output, language                      string
	clipID                                       string
	waterHorizon                                 bool
	detectFrom, detectTo, detectEvery, detectMin float64
	detectClasses, detectFormat                  string
	detectConfidence                             float64
	detectMatteTrackConfidenceGate               float64
	detectMatteOutput                            string
	detectMattePadding                           float64
	detectMatteEvery                             float64
	detectMatteTrackPeak                         float64
	detectMatteTrackSupport                      float64
	// textOnly makes load skip the font search, for a command that writes caption text and draws none.
	textOnly bool
	force    bool
	// top is sound's --top.
	top  int
	size string
	// base, ops, candidate and plan are edit's --base, --ops, --candidate and --plan; plan also selects the
	// candidate that check, graph, render, still, sheet and scope read.
	base, ops, candidate, plan string
	// replace and beforeCuts are edit plan's --replace and --before-cuts.
	replace, beforeCuts bool
	// planRevision is the revision the candidate of plan must have when it is loaded.
	planRevision string
	// list is guide's --list.
	list bool
	// origin is the directory the project belongs to when its file is elsewhere: check's --dir, or the directory of the
	// original project while a plan's candidate is the project. It is empty otherwise.
	origin   string
	checkDir string // check's --dir as given
	// shownFile, when set, is the file that load's refusing diagnostics name in place of a scratch copy.
	shownFile string
}

// dir returns the directory the project's media are relative to.
func (a *app) dir() string {
	if a.origin != "" {
		return a.origin
	}
	return folderOf(a.project)
}

// folderOf returns the folder that the files named in project, the path of a project file, are relative to.
func folderOf(project string) string { return filepath.Dir(project) }

// workDir returns dalcy's working directory, relative to dir; a plan has its own.
func (a *app) workDir() string {
	if a.plan != "" {
		return filepath.Join(workDir, plansDir, a.plan)
	}
	return workDir
}

func (a *app) previewDir() string { return filepath.Join(a.workDir(), "preview") }

// depth is how many directories below dir the working directory is.
func (a *app) depth() int { return strings.Count(filepath.ToSlash(a.workDir()), "/") + 1 }

// fullOutput returns the file a full render writes: the project's own (which -o replaced at load), or inside the plan's
// directory.
func (a *app) fullOutput(tl *project.Timeline) string {
	if a.plan != "" && a.renderOutput == "" {
		return filepath.Join(a.workDir(), filepath.Base(tl.Output.File))
	}
	return ""
}

// diagnostic is a project diagnostic, with the ffmpeg log details when ffmpeg failed.
type diagnostic struct {
	project.Diagnostic
	Log  string   `json:"log,omitempty"`
	Tail []string `json:"tail,omitempty"`
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	a := &app{stdout: stdout, stderr: stderr}
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitProject
	}
	command := args[0]
	switch {
	case slices.Contains(commandNames(), command):
	case command == "help" || command == "-h" || command == "-help" || command == "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		a.json = wantsJSON(args)
		names := commandNames()
		return a.fail(exitProject, "usage", fmt.Errorf("unknown command %q; use %s or %s", command,
			strings.Join(names[:len(names)-1], ", "), names[len(names)-1]))
	}

	fs := a.newFlags(command)
	operands, err := parseArgs(fs, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	if err != nil {
		// guide has no --json, so a refused --json prints as text.
		a.json = command != "guide" && wantsJSON(args)
		return a.fail(exitProject, "usage", err)
	}
	if command == "guide" {
		return a.guide(operands)
	}
	if (command == "sheet" || command == "sound") && len(operands) > 1 {
		return a.fail(exitProject, "usage", fmt.Errorf("%s takes at most one file", command))
	}
	if (command == "measure" || command == "verify" || a.rawFile(command)) && len(operands) != 1 {
		return a.fail(exitProject, "usage", fmt.Errorf("%s takes one file", command))
	}
	importing := command == "captions" && len(operands) > 0 && operands[0] == "import"
	if importing && len(operands) != 2 {
		return a.fail(exitProject, "usage", errors.New("captions import takes one .srt or .vtt file"))
	}
	if reason, refused := refusedPlan[command]; refused && a.plan != "" {
		return a.fail(exitProject, "usage", errors.New(reason))
	}
	if command == "edit" && len(operands) != 1 {
		return a.fail(exitProject, "usage", errors.New("edit takes plan or apply"))
	}
	if command == "check" {
		if err := a.useDir(fs); err != nil {
			return a.fail(exitProject, "usage", err)
		}
	}
	if a.plan != "" && command != "edit" {
		if err := a.usePlan(); err != nil {
			return a.fail(exitProject, "plan", err)
		}
	}
	takesFiles := command == "probe" || command == "sheet" || command == "sound" || command == "measure" || command == "verify" || a.rawFile(command) || command == "init"
	if !takesFiles && command != "edit" && command != "export" && !importing && len(operands) > 0 {
		return a.fail(exitProject, "usage", fmt.Errorf("%s takes no arguments; name the project with -p", command))
	}

	switch command {
	case "edit":
		return a.editCommand(ctx, operands[0])
	case "probe":
		return a.probe(ctx, operands)
	case "check":
		return a.check(ctx)
	case "graph":
		return a.graph(ctx)
	case "still":
		return a.still(ctx)
	case "sheet":
		return a.sheet(ctx, operands)
	case "scope":
		return a.scope(ctx)
	case "sound":
		return a.sound(ctx, operands)
	case "init":
		return a.initProject(ctx, operands)
	case "export":
		return a.export(ctx, operands)
	case "captions":
		if importing {
			return a.importCaptions(ctx, operands[1])
		}
		return a.captions(ctx)
	case "tighten":
		return a.tighten(ctx)
	case "level":
		return a.level(ctx)
	case "scenes", "silence", "transcribe":
		return a.understand(ctx, command, operands[0])
	case "detect":
		return a.detect(ctx, operands[0])
	case "measure":
		return a.measure(ctx, operands[0])
	case "verify":
		return a.verify(ctx, operands[0])
	default:
		return a.render(ctx)
	}
}

// useDir checks check's --dir and makes the project belong to that folder, as a project file in it does.
func (a *app) useDir(fs *flag.FlagSet) error {
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	switch {
	case !given["dir"]:
		return nil
	case given["plan"]:
		return errors.New("--dir cannot be used with --plan, which reads the plan's project in its own folder")
	case a.checkDir == "":
		return errors.New("--dir needs a folder")
	}
	st, err := os.Stat(a.checkDir)
	if err != nil {
		return fmt.Errorf("--dir: %w", err)
	}
	if !st.IsDir() {
		return fmt.Errorf("--dir: %s is not a folder", a.checkDir)
	}
	a.origin = filepath.Clean(a.checkDir) // as folderOf gives for a project file in it
	return nil
}

// newFlags returns the flag set of command, bound to a. The guide reads it to list each command's flags.
func (a *app) newFlags(command string) *flag.FlagSet {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if command == "guide" {
		fs.BoolVar(&a.list, "list", false, "list the topics instead of printing them")
		return fs
	}
	fs.BoolVar(&a.json, "json", false, "print JSON")
	if command != "probe" && command != "init" {
		fs.StringVar(&a.project, "p", project.DefaultFile, "project file")
	}
	if slices.Contains([]string{"render", "graph", "still", "sheet"}, command) {
		fs.BoolVar(&a.fullDecode, "full-decode", false, "decode every source from its first frame, without seeking")
	}
	switch command {
	case "init":
		fs.BoolVar(&a.force, "force", false, "replace an existing project")
		fs.StringVar(&a.size, "size", "", "output size WxH (default: the first video file)")
		fs.StringVar(&a.output, "o", "", "output file of the project (default out.mp4)")
	case "export":
		fs.BoolVar(&a.force, "force", false, "replace an existing file")
		fs.StringVar(&a.output, "o", "", "file to write, relative to the project; default <project name>.otio")
	case "edit":
		fs.StringVar(&a.base, "base", "", "revision the ops or the candidate apply to")
		fs.StringVar(&a.ops, "ops", "", "JSON file of ops")
		fs.StringVar(&a.candidate, "candidate", "", "edited copy of the whole project file, in place of --ops")
		fs.BoolVar(&a.replace, "replace", false, "let a layer.add take the place of the layer with its id")
		fs.BoolVar(&a.beforeCuts, "before-cuts", false, "put new layers before the project's first range.cut")
	case "check":
		fs.StringVar(&a.checkDir, "dir", "", "folder the project belongs to, for a project file kept elsewhere; default the project file's folder")
		fs.BoolVar(&a.draft, "draft", false, "check the scaled picture used by a browser-compatible draft render")
	case "graph":
		fs.StringVar(&a.draftRanges, "draft-ranges", "", "print the key of the draft render of each part of the timeline, as START-END,...")
	case "render":
		fs.StringVar(&a.span, "range", "", "part of the timeline, as START-END")
		fs.BoolVar(&a.draft, "draft", false, "write a browser-compatible H.264/AAC MP4 preview; scale pictures taller than 480 lines")
		fs.IntVar(&a.chunks, "chunks", 0, "render the picture in N parts and join them; 0 (the default) renders in one pass")
		fs.IntVar(&a.jobs, "jobs", 1, "parts rendered at once with --chunks")
		fs.BoolVar(&a.withReport, "report", false, "also write "+reportFileList())
		fs.StringVar(&a.renderOutput, "o", "", "file a full render writes, relative to the project and inside its folder; default output.file")
	case "scenes":
		fs.Float64Var(&a.threshold, "threshold", defaultSceneThreshold, "scdet score of a cut")
	case "tighten":
		fs.StringVar(&a.clipID, "clip", "", "id of the clip to tighten")
		fs.Float64Var(&a.noise, "noise", defaultSilenceNoise, "level in dB below which sound is silent")
		fs.Float64Var(&a.minSilence, "min", tightenSilenceMin, "shortest silence in seconds")
		fs.StringVar(&a.model, "model", "", "whisper model for languages with a filler list")
		fs.StringVar(&a.language, "language", "en", "spoken language (fillers reviewed for en and ja)")
	case "level":
		fs.StringVar(&a.clipID, "clip", "", "id of the clip to level")
		fs.BoolVar(&a.waterHorizon, "water-horizon", false, "look for a long boundary between water and sky")
	case "detect":
		fs.Float64Var(&a.detectFrom, "from", 0, "start time in source seconds")
		fs.Float64Var(&a.detectTo, "to", 0, "end time in source seconds")
		fs.Float64Var(&a.detectEvery, "every", 1, "sample spacing in seconds")
		fs.Float64Var(&a.detectMin, "min", 3, "minimum no-person span to suggest, in seconds")
		fs.StringVar(&a.model, "model", "", "OpenVINO IR XML model with a coco6 or ssd7 output")
		fs.StringVar(&a.detectClasses, "classes", "person:0", "comma-separated labels and class ids, such as person:0,car:2")
		fs.StringVar(&a.detectFormat, "format", "coco6", "OpenVINO output format: coco6 or ssd7")
		fs.Float64Var(&a.detectConfidence, "confidence", 0.4, "minimum detection confidence")
		fs.StringVar(&a.detectMatteOutput, "matte-out", "", "write a grayscale box matte under .dalcy/ui/analysis")
		fs.Float64Var(&a.detectMattePadding, "matte-padding", 0.25, "fraction to expand each detected box in a matte")
		fs.Float64Var(&a.detectMatteEvery, "matte-every", 0,
			"also read a frame this many seconds apart for the matte, in one pass; requires --matte-out and less than --every")
		fs.Float64Var(&a.detectMatteTrackPeak, "matte-track-peak", 0,
			"draw a track only when one of its boxes reaches this confidence, or three reach --matte-track-support; a weak face can stay uncovered; requires --matte-every; 0 is off")
		fs.Float64Var(&a.detectMatteTrackSupport, "matte-track-support", 0,
			"draw a box only within half a second of a box of its track that reaches this confidence, or in a short weak stretch between two such parts; requires --matte-every; 0 is off")
		fs.Float64Var(&a.detectMatteTrackConfidenceGate, "matte-track-confidence-gate", 0,
			"retain a weaker matte box only when its track met this confidence on the previous sample; requires --matte-out")
	case "silence":
		fs.Float64Var(&a.noise, "noise", defaultSilenceNoise, "level in dB below which sound is silent")
		fs.Float64Var(&a.minSilence, "min", defaultSilenceMin, "shortest silence in seconds")
	case "transcribe", "captions":
		fs.StringVar(&a.model, "model", "", "whisper model file")
		lang := "spoken language, such as en or ja; default en"
		if command == "captions" {
			lang += ", or the project's captions.language"
		}
		fs.StringVar(&a.language, "language", "", lang)
		if command == "captions" {
			fs.StringVar(&a.output, "o", "", "SRT file to write, relative to the project; default the project's captions.file, else captions.srt")
		}
	case "still", "scope":
		fs.StringVar(&a.at, "at", "", "timeline time")
	case "sound":
		fs.StringVar(&a.span, "range", "", fmt.Sprintf("span of the sound, as START-END in seconds (10s-15s) or, on the timeline, frames (240f-360f), %g to %g seconds long", inspect.SoundSpanMin, inspect.SoundSpanMax))
		fs.IntVar(&a.top, "top", inspect.SoundTopDefault, fmt.Sprintf("highest frequency of the spectrum in Hz, %d to %d", inspect.SoundTopMin, inspect.SoundTopMax))
		fs.BoolVar(&a.force, "force", false, "replace pictures that exist")
	}
	if command != "probe" && command != "measure" && command != "verify" && !a.rawFile(command) && command != "init" {
		fs.StringVar(&a.plan, "plan", "", "read the candidate of a plan")
	}
	return fs
}

// parseArgs parses flags placed before, between and after the operands, and returns the operands.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var operands []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return operands, nil
		}
		operands = append(operands, rest[0])
		args = rest[1:]
	}
}

func wantsJSON(args []string) bool {
	for _, a := range args {
		if a == "--json" || a == "-json" {
			return true
		}
	}
	return false
}

// emit writes v as the single JSON object of a successful command.
func (a *app) emit(v any) int {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintf(a.stderr, "failed to write JSON: %s\n", err)
		return exitProject
	}
	return exitOK
}

// report writes the diagnostics of a failed command and returns code.
func (a *app) report(code int, ds []diagnostic) int {
	if a.json {
		enc := json.NewEncoder(a.stderr)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"diagnostics": ds})
		return code
	}
	for _, d := range ds {
		if d.File == "" {
			fmt.Fprintf(a.stderr, "dalcy: %s\n", d.Message)
		} else {
			fmt.Fprintln(a.stderr, d.String())
		}
		if len(d.Tail) > 0 {
			fmt.Fprintf(a.stderr, "%s\nfull log: %s\n", strings.Join(d.Tail, "\n"), d.Log)
		}
	}
	return code
}

func (a *app) fail(code int, kind string, err error) int {
	return a.report(code, []diagnostic{{Diagnostic: project.Diagnostic{
		Severity: project.SeverityError, Code: kind, Message: err.Error(),
	}}})
}

func (a *app) probe(ctx context.Context, files []string) int {
	if len(files) == 0 {
		return a.fail(exitProject, "usage", errors.New("probe needs at least one file"))
	}
	tools, err := ffmpeg.Find(ctx)
	if err != nil {
		return a.fail(exitFFmpeg, "ffmpeg", err)
	}
	prober := ffmpeg.NewProber(tools, "")
	var infos []*ffmpeg.MediaInfo
	var failed []diagnostic
	for _, file := range files {
		info, err := prober.Probe(ctx, file)
		if err != nil {
			failed = append(failed, diagnostic{Diagnostic: project.Diagnostic{
				Severity: project.SeverityError, Code: project.CodeMediaFile, Message: err.Error(),
			}})
			continue
		}
		infos = append(infos, info)
	}
	if len(failed) > 0 {
		return a.report(exitProject, failed)
	}
	if a.json {
		// The JSON gives the picture as it is shown, as every reader of probe wants it; rotation says how it is stored.
		for _, info := range infos {
			if v := info.Video; v != nil {
				v.Width, v.Height = v.DisplaySize()
			}
		}
		return a.emit(map[string]any{"files": infos})
	}
	for _, info := range infos {
		fmt.Fprintln(a.stdout, describe(info))
	}
	return exitOK
}

func describe(info *ffmpeg.MediaInfo) string {
	parts := []string{fmt.Sprintf("%.3fs", info.Duration)}
	if v := info.Video; v != nil {
		w, h := v.DisplaySize()
		parts = append(parts, fmt.Sprintf("video %s %dx%d %.3f fps", v.Codec, w, h, v.FrameRate()))
		if v.Rotation != 0 {
			parts = append(parts, fmt.Sprintf("rotation %d (stored %dx%d)", v.Rotation, v.Width, v.Height))
		}
	}
	if s := info.Audio; s != nil {
		parts = append(parts, fmt.Sprintf("audio %s %d Hz %d ch", s.Codec, s.SampleRate, s.Channels))
	}
	return info.Path + ": " + strings.Join(parts, ", ")
}

// rawFile reports whether command reads one raw media file and no project.
func (a *app) rawFile(command string) bool {
	return command == "scenes" || command == "silence" || command == "transcribe" || command == "detect"
}
