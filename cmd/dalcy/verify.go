package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/dalcyhq/dalcy/internal/inspect"
	"github.com/dalcyhq/dalcy/internal/project"
)

// measureFile probes and measures one file. The measurement's working files go into .dalcy/ under dir. When the
// returned measurement is nil, the failure has been reported and code is the exit status.
func (a *app) measureFile(ctx context.Context, tools *ffmpeg.Tools, dir, file string) (*inspect.Measurement, int) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, a.fail(exitProject, project.CodeMediaFile, err)
	}
	info, err := ffmpeg.NewProber(tools, "").Probe(ctx, abs)
	if err != nil {
		return nil, a.fail(exitProject, project.CodeMediaFile, err)
	}
	if info.Video == nil {
		return nil, a.fail(exitProject, project.CodeMediaFile, fmt.Errorf("%s has no picture", file))
	}
	work, err := filepath.Abs(filepath.Join(dir, a.workDir()))
	if err != nil {
		return nil, a.fail(exitProject, "write", err)
	}
	m, err := inspect.Measure(ctx, tools, abs, info, work)
	if err != nil {
		return nil, a.ffmpegFailed(err)
	}
	return m, exitOK
}

func (a *app) measure(ctx context.Context, file string) int {
	tools, err := ffmpeg.Find(ctx)
	if err != nil {
		return a.fail(exitFFmpeg, "ffmpeg", err)
	}
	m, code := a.measureFile(ctx, tools, filepath.Dir(a.project), file)
	if m == nil {
		return code
	}
	if a.json {
		return a.emit(m)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	fmt.Fprintln(a.stdout, string(b))
	return exitOK
}

func (a *app) verifyFile(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, file string) (*inspect.Report, int) {
	m, code := a.measureFile(ctx, tools, tl.Dir, file)
	if m == nil {
		return nil, code
	}
	report, err := inspect.Verify(ctx, tools, tl, file, m)
	if err != nil {
		return nil, a.fail(exitFFmpeg, "ffmpeg", err)
	}
	return report, exitOK
}

func (a *app) verify(ctx context.Context, file string) int {
	tools, tl, _, code := a.load(ctx)
	if tl == nil {
		return code
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return a.fail(exitProject, project.CodeMediaFile, err)
	}
	if code := a.readAnalyses(tools, tl); code != exitOK {
		return code
	}
	report, code := a.verifyFile(ctx, tools, tl, abs)
	if report == nil {
		return code
	}
	if !report.Pass {
		return a.verifyFailed(abs, report.Checks)
	}
	if a.json {
		return a.emit(report)
	}
	a.printChecks(report.Checks)
	return exitOK
}

// inspectRender verifies a full render. With --report it also writes `<output>.verify.json` and `<output>.sheet.png`
// beside it, recording their paths in res.
func (a *app) inspectRender(ctx context.Context, tools *ffmpeg.Tools, tl *project.Timeline, res *renderResult) (*inspect.Report, int) {
	report, code := a.verifyFile(ctx, tools, tl, res.Output)
	if report == nil {
		return nil, code
	}
	if !a.withReport {
		return report, exitOK
	}
	stem := strings.TrimSuffix(res.Output, filepath.Ext(res.Output))
	res.VerifyReport, res.Sheet = stem+verifyReportExt, stem+sheetExt
	b, err := json.MarshalIndent(report, "", "  ")
	if err == nil {
		err = os.WriteFile(res.VerifyReport, append(b, '\n'), 0o644)
	}
	if err != nil {
		return nil, a.fail(exitProject, "write", fmt.Errorf("failed to write the verify report: %w", err))
	}
	// A file with the wrong frame count still gets a sheet, which shows what it holds.
	sf := a.sheetFiles(res.Sheet)
	if _, code := a.runSheet(ctx, tools, tl.Dir, sf, inspect.RenderSheet(tl, res.Output, sf)); code != exitOK {
		return nil, code
	}
	return report, exitOK
}

func (a *app) printChecks(checks []inspect.Check) {
	for _, c := range checks {
		fmt.Fprintf(a.stdout, "%s %s: %s\n", c.Status, c.Name, c.Message)
	}
}

// verifyFailed reports the failed checks and warnings of file as diagnostics and returns the verify exit status.
func (a *app) verifyFailed(file string, checks []inspect.Check) int {
	var ds []diagnostic
	for _, c := range checks {
		severity := project.SeverityWarning
		switch c.Status {
		case inspect.StatusPass:
			continue
		case inspect.StatusFail:
			severity = project.SeverityError
		}
		ds = append(ds, diagnostic{Diagnostic: project.Diagnostic{
			Severity: severity, Code: "verify_" + c.Name, File: file, Message: c.Message,
		}})
	}
	return a.report(exitVerify, ds)
}
