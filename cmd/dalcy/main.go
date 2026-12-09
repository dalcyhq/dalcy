// Command dalcy is a headless video editor: it checks a project file and renders it with FFmpeg.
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
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/project"
)

// Exit codes.
const (
	exitOK      = 0
	exitProject = 1 // the request or the project has problems
	exitFFmpeg  = 2 // ffmpeg or ffprobe is missing or failed
	exitVerify  = 3 // a verify check failed
)

const usage = `usage:
  dalcy probe [--json] <file>...
  dalcy check [-p project] [--json]
  dalcy render [-p project] [--range A-B] [--draft] [--json]
  dalcy graph [-p project] [--json]
  dalcy still --at T [-p project] [--json]
  dalcy sheet [-p project] [--json] [<file>]
  dalcy scope --at T [-p project] [--json]
  dalcy measure [-p project] [--json] <file>
  dalcy verify [-p project] [--json] <file>

The project file is ` + project.DefaultFile + ` in the current directory unless -p names another.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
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
	// at is still's --at.
	at string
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
	switch command {
	case "probe", "check", "render", "graph", "still", "sheet", "scope", "measure", "verify":
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		a.json = wantsJSON(args)
		return a.fail(exitProject, "usage", fmt.Errorf("unknown command %q; use probe, check, render, graph, still, sheet, scope, measure or verify", command))
	}

	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&a.json, "json", false, "print JSON")
	if command != "probe" {
		fs.StringVar(&a.project, "p", project.DefaultFile, "project file")
	}
	switch command {
	case "render":
		fs.StringVar(&a.span, "range", "", "part of the timeline, as START-END")
		fs.BoolVar(&a.draft, "draft", false, "480p with a fast preset")
	case "still", "scope":
		fs.StringVar(&a.at, "at", "", "timeline time")
	}
	operands, err := parseArgs(fs, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, usage)
		return exitOK
	}
	if err != nil {
		a.json = wantsJSON(args)
		return a.fail(exitProject, "usage", err)
	}
	if command == "sheet" && len(operands) > 1 {
		return a.fail(exitProject, "usage", errors.New("sheet takes at most one file"))
	}
	if (command == "measure" || command == "verify") && len(operands) != 1 {
		return a.fail(exitProject, "usage", fmt.Errorf("%s takes one file", command))
	}
	takesFiles := command == "probe" || command == "sheet" || command == "measure" || command == "verify"
	if !takesFiles && len(operands) > 0 {
		return a.fail(exitProject, "usage", fmt.Errorf("%s takes no arguments; name the project with -p", command))
	}

	switch command {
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
	case "measure":
		return a.measure(ctx, operands[0])
	case "verify":
		return a.verify(ctx, operands[0])
	default:
		return a.render(ctx)
	}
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
		parts = append(parts, fmt.Sprintf("video %s %dx%d %.3f fps", v.Codec, v.Width, v.Height, v.FrameRate()))
	}
	if s := info.Audio; s != nil {
		parts = append(parts, fmt.Sprintf("audio %s %d Hz %d ch", s.Codec, s.SampleRate, s.Channels))
	}
	return info.Path + ": " + strings.Join(parts, ", ")
}
