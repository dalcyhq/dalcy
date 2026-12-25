package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/dalcyhq/dalcy/internal/project"
)

// plansDir holds the plans, relative to the working directory.
const plansDir = "plans"

var planIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// planFile is what a plan records beside its candidate project.
type planFile struct {
	ID        string `json:"id"`
	Base      string `json:"base_revision"`
	Candidate string `json:"candidate_revision"`
}

type planStep struct {
	Index int    `json:"index"`
	Op    string `json:"op"`
	ID    string `json:"id,omitempty"`
	// From and To are frames of the program as it was before this step.
	From int `json:"from_frame"`
	To   int `json:"to_frame"`
	// FramesBefore and FramesAfter are the picture length around the step.
	FramesBefore int `json:"frames_before"`
	FramesAfter  int `json:"frames_after"`
}

type planResult struct {
	Level       *levelResult         `json:"level,omitempty"`
	Plan        string               `json:"plan"`
	Base        string               `json:"base_revision"`
	Candidate   string               `json:"candidate_revision"`
	Frames      int                  `json:"frames"`
	Steps       []planStep           `json:"steps"`
	Diagnostics []project.Diagnostic `json:"diagnostics"`
}

type applyResult struct {
	Status   string `json:"status"`
	Plan     string `json:"plan"`
	Revision string `json:"revision"`
}

// planPath returns the directory of plan id beside the project file.
func (a *app) planPath(id string) (string, error) {
	if !planIDRe.MatchString(id) {
		return "", fmt.Errorf("%q is not a plan id", id)
	}
	return filepath.Join(a.dir(), workDir, plansDir, id), nil
}

// readPlan reads a plan and checks that its candidate is the one that was planned.
func (a *app) readPlan(id string) (meta planFile, file string, candidate []byte, err error) {
	dir, err := a.planPath(id)
	if err != nil {
		return meta, "", nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "plan.json"))
	if err != nil {
		return meta, "", nil, fmt.Errorf("there is no plan %s: %w", id, err)
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return meta, "", nil, fmt.Errorf("plan %s is unreadable: %w", id, err)
	}
	file = filepath.Join(dir, "edit.dalcy.yaml")
	candidate, err = os.ReadFile(file)
	if err != nil || meta.ID != id || project.Revision(candidate) != meta.Candidate || project.PlanID(meta.Base, meta.Candidate) != id {
		return meta, "", nil, fmt.Errorf("the candidate of plan %s has changed since it was planned", id)
	}
	return meta, file, candidate, nil
}

// usePlan points the commands at the candidate of plan a.plan. Its media are read beside the original project, and
// everything written goes into the plan's directory.
func (a *app) usePlan() error {
	meta, file, _, err := a.readPlan(a.plan)
	if err != nil {
		return err
	}
	// The candidate is read again when it is loaded, and must still be what was checked.
	a.origin, a.project, a.planRevision = folderOf(a.project), file, meta.Candidate
	return nil
}

// editCommand runs `edit plan` or `edit apply`.
func (a *app) editCommand(ctx context.Context, sub string) int {
	switch sub {
	case "plan":
		return a.editPlan(ctx)
	case "apply":
		return a.editApply()
	}
	return a.fail(exitProject, "usage", fmt.Errorf("edit takes plan or apply, not %q", sub))
}

func (a *app) editPlan(ctx context.Context) int {
	if a.base == "" || a.ops == "" && a.candidate == "" {
		return a.fail(exitProject, "usage", errors.New("edit plan needs --base REVISION and --ops FILE or --candidate FILE"))
	}
	if a.candidate != "" && (a.ops != "" || a.replace || a.beforeCuts) {
		return a.fail(exitProject, "usage", errors.New("--candidate is a whole project file, so it takes no --ops, --replace or --before-cuts"))
	}
	src, err := os.ReadFile(a.project)
	if err != nil {
		return a.fail(exitProject, "project_file", err)
	}
	base := project.Revision(src)
	if base != a.base {
		return a.fail(exitProject, "stale_base", fmt.Errorf("the project is at revision %s, not %s", base, a.base))
	}
	if a.candidate != "" {
		candidate, err := os.ReadFile(a.candidate)
		if err != nil {
			return a.fail(exitProject, "usage", err)
		}
		if bytes.Equal(candidate, src) {
			return a.fail(exitProject, "usage", errors.New("--candidate is the same as the project, so there is nothing to plan"))
		}
		return a.publishCandidate(ctx, base, candidate, nil, nil)
	}
	raw, err := os.ReadFile(a.ops)
	if err != nil {
		return a.fail(exitProject, "usage", err)
	}
	var add []project.Op
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	const opsForm = "--ops is a JSON array of one or more operations, with the fields op, id, from, to, effects and rect"
	if err := dec.Decode(&add); err != nil {
		return a.fail(exitProject, "usage", fmt.Errorf("%s: %w", opsForm, err))
	}
	if len(add) == 0 {
		return a.fail(exitProject, "usage", fmt.Errorf("%s: the array is empty", opsForm))
	}
	return a.publishPlan(ctx, src, add, nil)
}

func (a *app) publishPlan(ctx context.Context, src []byte, add []project.Op, level *levelResult) int {
	candidate, at, err := project.PlanOps(src, add, a.replace, a.beforeCuts)
	if err != nil {
		return a.fail(exitProject, "project_file", err)
	}
	return a.publishCandidate(ctx, project.Revision(src), candidate, at, level)
}

// publishCandidate checks candidate, the bytes of a whole project file, and keeps it as a plan on revision base. at are
// the indexes of the ops that the plan added, which its steps describe.
func (a *app) publishCandidate(ctx context.Context, base string, candidate []byte, at []int, level *levelResult) int {
	rev := project.Revision(candidate)
	id := project.PlanID(base, rev)
	dir, _ := a.planPath(id)
	// The candidate is checked in a scratch directory and published only when it is sound, so that a failed retry
	// leaves a plan already made as it was.
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return a.fail(exitProject, "write", err)
	}
	scratch, err := os.MkdirTemp(filepath.Dir(dir), id+".tmp-")
	if err != nil {
		return a.fail(exitProject, "write", err)
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	meta, _ := json.Marshal(planFile{ID: id, Base: base, Candidate: rev})
	if err := writeAll(scratch, map[string][]byte{"edit.dalcy.yaml": candidate, "plan.json": meta}); err != nil {
		return a.fail(exitProject, "write", err)
	}
	a.origin, a.project = folderOf(a.project), filepath.Join(scratch, "edit.dalcy.yaml")
	// Diagnostics name the candidate where the plan publishes it, not the scratch copy that is removed.
	a.shownFile = filepath.Join(dir, "edit.dalcy.yaml")
	_, tl, ds, code := a.load(ctx)
	if tl == nil {
		return code
	}
	// A plan already published under this ID stands only if it is whole. A damaged one is left alone, never replaced:
	// the rename fails while the name is taken.
	if err := os.Rename(scratch, dir); err != nil {
		if _, _, _, bad := a.readPlan(id); bad != nil {
			return a.fail(exitProject, "plan", fmt.Errorf("%s holds a damaged plan (%v); remove it and plan again", dir, bad))
		}
	}
	for i := range ds {
		ds[i].File = a.shownFile
	}
	res := planResult{Level: level, Plan: id, Base: base, Candidate: rev, Frames: tl.Frames(), Diagnostics: ds}
	res.Steps = planSteps(tl, at)
	if a.json {
		return a.emit(res)
	}
	a.warn(ds)
	if level != nil {
		a.printLevel(level)
	}
	fmt.Fprintf(a.stdout, "plan %s: %d frames\n", id, res.Frames)
	for _, s := range res.Steps {
		if s.Op == project.OpClipLevel {
			fmt.Fprintf(a.stdout, "  op %d %s clip %q\n", s.Index, s.Op, s.ID)
			continue
		}
		fmt.Fprintf(a.stdout, "  op %d %s frames %d-%d: %d -> %d frames\n", s.Index, s.Op, s.From, s.To, s.FramesBefore, s.FramesAfter)
	}
	return exitOK
}

func (a *app) editApply() int {
	meta, _, candidate, err := a.readPlan(a.plan)
	if err != nil {
		return a.fail(exitProject, "plan", err)
	}
	// Only one apply changes the project at a time.
	unlock, err := lockFile(filepath.Join(folderOf(a.project), workDir, "apply.lock"))
	if err != nil {
		return a.fail(exitProject, "locked", err)
	}
	defer unlock()

	live, err := os.ReadFile(a.project)
	if err != nil {
		return a.fail(exitProject, "project_file", err)
	}
	status := "applied"
	switch rev := project.Revision(live); rev {
	case meta.Candidate:
		status = "already_applied"
	case meta.Base:
		if err := replaceFile(a.project, candidate); err != nil {
			return a.fail(exitProject, "write", err)
		}
	default:
		return a.fail(exitProject, "stale_base", fmt.Errorf("the project is at revision %s; plan %s was made at %s", rev, meta.ID, meta.Base))
	}
	if a.json {
		return a.emit(applyResult{Status: status, Plan: meta.ID, Revision: meta.Candidate})
	}
	fmt.Fprintf(a.stdout, "%s: revision %s\n", status, meta.Candidate)
	return exitOK
}

// writeAll writes files into dir, creating it.
func writeAll(dir string, files map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// replaceFile replaces path with data in one step, so a reader sees the old file or the new one.
func replaceFile(path string, data []byte) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".dalcy-apply-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// planSteps describes the ops of tl at the given indexes.
func planSteps(tl *project.Timeline, at []int) []planStep {
	steps := []planStep{}
	for _, i := range at {
		s := tl.Steps[i]
		step := planStep{Index: i, Op: "range.cut", From: s.From, To: s.To,
			FramesBefore: tl.FramesAfter(i), FramesAfter: tl.FramesAfter(i + 1)}
		if s.Layer != nil {
			step.Op, step.ID = "layer.add", s.Layer.ID
		} else if s.LevelClip != nil {
			step.Op, step.ID = project.OpClipLevel, s.LevelClip.ID
		}
		steps = append(steps, step)
	}
	return steps
}

// lockFile takes the lock file at path, waiting a little for another holder, and returns the function that frees it.
func lockFile(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	for range 100 {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, fmt.Errorf("%s is held; remove it if no other dalcy is running", path)
}
