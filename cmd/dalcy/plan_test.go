package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type checked struct {
	Revision string `json:"revision"`
	Frames   int    `json:"frames"`
	Steps    []struct {
		Index int    `json:"index"`
		Op    string `json:"op"`
	} `json:"steps"`
}

type planned struct {
	Plan      string `json:"plan"`
	Base      string `json:"base_revision"`
	Candidate string `json:"candidate_revision"`
	Frames    int    `json:"frames"`
	Steps     []struct {
		Index        int    `json:"index"`
		Op           string `json:"op"`
		FramesBefore int    `json:"frames_before"`
		FramesAfter  int    `json:"frames_after"`
	} `json:"steps"`
}

type applied struct {
	Status   string `json:"status"`
	Revision string `json:"revision"`
}

const (
	layerOp = `{"op": "layer.add", "id": "grade", "from": "28s", "to": "34s", "effects": [{"color": {"saturation": 0}}]}`
	cutOp   = `{"op": "range.cut", "from": "30s", "to": "32s"}`
)

// planDir is a project of the 40-second numbered shot, with no ops, and its working helpers.
func planDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	numberedShot(t, filepath.Join(dir, "shot.mov"))
	writeProject(t, dir, "edit.dalcy.yaml", `# kept as written
dalcy: 1
output: {file: out.mp4, size: 64x48, fps: 24, video: {crf: 0, preset: ultrafast}}
media: {shot: shot.mov}
tracks:
  - name: main
    kind: video
    clips: [{id: a, media: shot, in: 0s, out: 30s}, {id: b, media: shot, in: 30s, out: 40s}]
`)
	return dir
}

func revision(t *testing.T, dir string) string {
	t.Helper()
	var c checked
	runJSON(t, dir, &c, "check")
	return c.Revision
}

func plan(t *testing.T, dir string, ops ...string) planned {
	t.Helper()
	list := "["
	for i, op := range ops {
		if i > 0 {
			list += ","
		}
		list += op
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ops.json"), []byte(list+"]"), 0o644))
	var p planned
	runJSON(t, dir, &p, "edit", "plan", "--base", revision(t, dir), "--ops", "ops.json")
	return p
}

func apply(t *testing.T, dir, plan string) applied {
	t.Helper()
	var a applied
	runJSON(t, dir, &a, "edit", "apply", "--plan", plan)
	return a
}

func read(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	return string(data)
}

// Either order of the two edits is planned, looked at, applied and reloaded, and gives the program of the same
// edits written by hand.
func TestPlanThenApply(t *testing.T) {
	handwritten := t.TempDir()
	for name, ops := range map[string][]string{"layer-cut": {layerOp, cutOp}, "cut-layer": {cutOp, layerOp}} {
		t.Run(name, func(t *testing.T) {
			dir := planDir(t)
			// The project this order should produce, written by hand.
			numberedShot(t, filepath.Join(handwritten, "shot.mov"))
			opsProject(t, handwritten, name, map[string]string{"layer-cut": grayLayer + twoSecondCut, "cut-layer": twoSecondCut + grayLayer}[name])
			var want outputResult
			runJSON(t, handwritten, &want, "render", "-p", name+".dalcy.yaml")

			p := plan(t, dir, ops...)
			require.Equal(t, 912, p.Frames)
			require.Len(t, p.Steps, 2)
			require.Equal(t, 960, p.Steps[0].FramesBefore)
			require.Equal(t, p.Steps[0].FramesAfter, p.Steps[1].FramesBefore)
			require.Equal(t, 912, p.Steps[1].FramesAfter)

			// The project is untouched until apply, and the previews stay in the plan's directory.
			before := read(t, filepath.Join(dir, "edit.dalcy.yaml"))
			var still outputResult
			runJSON(t, dir, &still, "still", "--plan", p.Plan, "--at", "32s")
			var part outputResult
			runJSON(t, dir, &part, "render", "--plan", p.Plan, "--range", "31s-33s")
			var full verified
			runJSON(t, dir, &full, "render", "--plan", p.Plan)
			requirePass(t, full)
			for _, out := range []string{still.Output, part.Output, full.Output} {
				require.Contains(t, out, filepath.Join(".dalcy", "plans", p.Plan))
			}
			require.NoDirExists(t, filepath.Join(dir, ".dalcy", "preview"))
			require.NoFileExists(t, filepath.Join(dir, "out.mp4"))
			require.Equal(t, before, read(t, filepath.Join(dir, "edit.dalcy.yaml")))
			require.Equal(t, decodeFrames(t, want.Output), decodeFrames(t, full.Output))
			require.Equal(t, decodeFrames(t, want.Output)[744:792], decodeFrames(t, part.Output))

			require.Equal(t, "applied", apply(t, dir, p.Plan).Status)
			var after checked
			runJSON(t, dir, &after, "check")
			require.Equal(t, p.Candidate, after.Revision)
			require.Len(t, after.Steps, 2)
			require.Contains(t, read(t, filepath.Join(dir, "edit.dalcy.yaml")), "# kept as written")
			var reloaded verified
			runJSON(t, dir, &reloaded, "render")
			require.Equal(t, decodeFrames(t, want.Output), decodeFrames(t, reloaded.Output))

		})
	}
}

// One batch and two give the same project file.
func TestPlanBatches(t *testing.T) {
	one, two := planDir(t), planDir(t)
	apply(t, one, plan(t, one, layerOp, cutOp).Plan)
	apply(t, two, plan(t, two, layerOp).Plan)
	apply(t, two, plan(t, two, cutOp).Plan)
	require.Equal(t, read(t, filepath.Join(one, "edit.dalcy.yaml")), read(t, filepath.Join(two, "edit.dalcy.yaml")))
}

// A plan made on an old revision is stale, applying twice is harmless, and a failed step makes no plan.
func TestPlanStaleAndRetry(t *testing.T) {
	dir := planDir(t)
	file := filepath.Join(dir, "edit.dalcy.yaml")
	first, second := plan(t, dir, layerOp), plan(t, dir, cutOp)
	require.NotEqual(t, first.Plan, second.Plan)

	require.Equal(t, "applied", apply(t, dir, first.Plan).Status)
	applied := read(t, file)
	require.Equal(t, "already_applied", apply(t, dir, first.Plan).Status)
	res := runDalcy(t, dir, "edit", "apply", "--plan", second.Plan, "--json")
	require.Equal(t, 1, res.code)
	require.Contains(t, string(res.stderr), "stale_base")
	require.Equal(t, applied, read(t, file))

	// A plan is made only on the live revision.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ops.json"), []byte("["+cutOp+"]"), 0o644))
	res = runDalcy(t, dir, "edit", "plan", "--base", first.Base, "--ops", "ops.json", "--json")
	require.Equal(t, 1, res.code)
	require.Contains(t, string(res.stderr), "stale_base")
}

func TestPlanBadStep(t *testing.T) {
	dir := planDir(t)
	before := read(t, filepath.Join(dir, "edit.dalcy.yaml"))
	bad := `{"op": "range.cut", "from": "0s", "to": "99s"}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ops.json"), []byte("["+layerOp+","+bad+","+layerOp+"]"), 0o644))
	res := runDalcy(t, dir, "edit", "plan", "--base", revision(t, dir), "--ops", "ops.json", "--json")
	require.Equal(t, 1, res.code)
	require.Contains(t, string(res.stderr), "ops[1]")
	require.Contains(t, string(res.stderr), `"range"`)
	entries, _ := os.ReadDir(filepath.Join(dir, ".dalcy", "plans"))
	require.Empty(t, entries, "no plan is kept")
	require.Equal(t, before, read(t, filepath.Join(dir, "edit.dalcy.yaml")))
}

// The candidate is the one that was planned.
func TestPlanChanged(t *testing.T) {
	dir := planDir(t)
	p := plan(t, dir, layerOp)
	candidate := filepath.Join(dir, ".dalcy", "plans", p.Plan, "edit.dalcy.yaml")
	require.NoError(t, os.WriteFile(candidate, []byte(read(t, candidate)+"\n# edited\n"), 0o644))
	for _, args := range [][]string{{"edit", "apply", "--plan", p.Plan}, {"check", "--plan", p.Plan}} {
		res := runDalcy(t, dir, append(args, "--json")...)
		require.Equal(t, 1, res.code, "%v", args)
		require.Contains(t, string(res.stderr), "has changed")
	}
	require.Equal(t, 1, runDalcy(t, dir, "check", "--plan", "../../x", "--json").code)
}

// The saved command of a plan replays from any directory and writes inside the plan; graph shows the same output.
func TestPlanReplay(t *testing.T) {
	dir := planDir(t)
	p := plan(t, dir, layerOp, cutOp)
	var full struct {
		Output string `json:"output"`
		Script string `json:"script"`
	}
	runJSON(t, dir, &full, "render", "--plan", p.Plan)
	want := decodeFrames(t, full.Output)
	require.NoError(t, os.Remove(full.Output))

	elsewhere := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "sh", full.Script)
	cmd.Dir = elsewhere
	cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(ffmpegPath())+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	require.Equal(t, want, decodeFrames(t, full.Output))
	require.NoFileExists(t, filepath.Join(dir, "out.mp4"))

	var g struct {
		Command []string `json:"command"`
	}
	runJSON(t, dir, &g, "graph", "--plan", p.Plan)
	require.Equal(t, filepath.Join(".dalcy", "plans", p.Plan, "out.mp4"), g.Command[len(g.Command)-1])
}

// A retry that fails leaves a plan made earlier as it was.
func TestPlanRetryKeepsPlan(t *testing.T) {
	dir := planDir(t)
	p := plan(t, dir, layerOp, cutOp)
	files := filepath.Join(dir, ".dalcy", "plans", p.Plan)
	before := read(t, filepath.Join(files, "edit.dalcy.yaml")) + read(t, filepath.Join(files, "plan.json"))

	require.NoError(t, os.Rename(filepath.Join(dir, "shot.mov"), filepath.Join(dir, "gone.mov")))
	res := runDalcy(t, dir, "edit", "plan", "--base", p.Base, "--ops", "ops.json", "--json")
	require.Equal(t, 1, res.code)
	require.Equal(t, before, read(t, filepath.Join(files, "edit.dalcy.yaml"))+read(t, filepath.Join(files, "plan.json")))
	entries, err := os.ReadDir(filepath.Join(dir, ".dalcy", "plans"))
	require.NoError(t, err)
	require.Len(t, entries, 1, "no scratch directory is left")
}

// A project whose top level is a flow mapping is refused; an `ops` list in flow style is extended and the keys after
// it stay.
func TestPlanYAMLFormats(t *testing.T) {
	dir := planDir(t)
	flow := `{dalcy: 1, output: {file: out.mp4, size: 64x48, fps: 24}, media: {shot: shot.mov}, ops: [],
  tracks: [{name: main, kind: video, clips: [{media: shot, in: 0s, out: 40s}]}]}`
	writeProject(t, dir, "flow.dalcy.yaml", flow)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ops.json"), []byte("["+cutOp+"]"), 0o644))
	var c checked
	runJSON(t, dir, &c, "check", "-p", "flow.dalcy.yaml")
	res := runDalcy(t, dir, "edit", "plan", "-p", "flow.dalcy.yaml", "--base", c.Revision, "--ops", "ops.json", "--json")
	require.Equal(t, 1, res.code)
	require.Contains(t, string(res.stderr), "block mapping")
	require.NoDirExists(t, filepath.Join(dir, ".dalcy", "plans"))

	writeProject(t, dir, "seq.dalcy.yaml", `dalcy: 1
ops: [{op: range.cut, from: 1s, to: 2s}]
output: {file: out.mp4, size: 64x48, fps: 24}
media: {shot: shot.mov}
tracks:
  - {name: main, kind: video, clips: [{media: shot, in: 0s, out: 40s}]}
`)
	runJSON(t, dir, &c, "check", "-p", "seq.dalcy.yaml")
	var p planned
	runJSON(t, dir, &p, "edit", "plan", "-p", "seq.dalcy.yaml", "--base", c.Revision, "--ops", "ops.json")
	require.Equal(t, "applied", func() string {
		var a applied
		runJSON(t, dir, &a, "edit", "apply", "-p", "seq.dalcy.yaml", "--plan", p.Plan)
		return a.Status
	}())
	runJSON(t, dir, &c, "check", "-p", "seq.dalcy.yaml")
	require.Len(t, c.Steps, 2)
	require.Contains(t, read(t, filepath.Join(dir, "seq.dalcy.yaml")), "tracks:")
}
