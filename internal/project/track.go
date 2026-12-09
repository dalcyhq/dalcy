package project

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
)

// The rules that turn a tracker file into keys. `dalcy guide` prints them from these constants.
const (
	// TrackTolerance is the most, in pixels of the output picture, that the keys made from a tracker file may be off the
	// per-frame position the file gives, at any frame of the clip.
	TrackTolerance = 0.5
	// MaxTrackKeys is the most keys one curve made from a tracker file may have.
	MaxTrackKeys = 1000
	// MaxTrackPoints is the most points a tracker file may hold.
	MaxTrackPoints = 20000
	// MaxTrackFrames is the longest clip, in frames, that can follow a track. The resolver holds a position for each
	// frame, so the clip's length, not only the file, sets the memory it takes.
	MaxTrackFrames = 100000
	// MaxTrackBytes is the largest tracker file.
	MaxTrackBytes = 4 << 20
)

// trackPoint is one point of a tracker file: where the tracked thing is in the output picture, t seconds into the clip.
type trackPoint struct {
	T *float64 `json:"t"`
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
}

type trackFile struct {
	Points []trackPoint `json:"points"`
}

// follow is a `follow` field of a clip's transform or window, read: where the tracked point is at every frame of the
// clip, in pixels of the output picture, and the offset to add to it.
type follow struct {
	X, Y   []float64
	DX, DY float64
}

// follow reads `{file, offset}` and the tracker file it names, for a clip of length frames. Every refusal names the
// file and the field.
func (r *resolver) follow(tl *Timeline, p fieldPath, raw any, length int) (*follow, bool) {
	fields, _ := raw.(map[string]any)
	if !r.onlyFields(p, fields, fieldSets["follow"]...) {
		return nil, false
	}
	file, _ := fields["file"].(string)
	if file == "" {
		r.d.errorf(CodeRequired, p.child("file"), "follow takes a `file`, a tracker file of points")
		return nil, false
	}
	var dx, dy float64
	if v, set := fields["offset"]; set {
		pair, _ := v.([]any)
		x, xok := number(first(pair))
		y, yok := number(last(pair))
		if len(pair) != 2 || !xok || !yok || math.Abs(x) > 1e5 || math.Abs(y) > 1e5 {
			r.d.errorf(CodeInvalid, p.child("offset"), "offset is [dx, dy], two numbers of pixels")
			return nil, false
		}
		dx, dy = x, y
	}
	if length > MaxTrackFrames {
		r.d.errorf(CodeRange, p, "a clip of %d frames is too long to follow %s; the most is %d frames", length, file, MaxTrackFrames)
		return nil, false
	}
	points, ok := r.trackPoints(p.child("file"), file)
	if !ok {
		return nil, false
	}
	span := float64(length) / float64(tl.FPS)
	inside := 0
	for _, pt := range points {
		if *pt.T <= span {
			inside++
		}
	}
	if inside < 2 {
		r.d.errorf(CodeRange, p.child("file"), "tracker file %s has %d points inside the clip's first %gs; it needs at least 2, with t counted from the clip's start",
			file, inside, span)
		return nil, false
	}
	if !slices.Contains(tl.TrackFiles, filepath.Clean(file)) {
		tl.TrackFiles = append(tl.TrackFiles, filepath.Clean(file))
	}
	f := &follow{X: make([]float64, length), Y: make([]float64, length), DX: dx, DY: dy}
	next := 0
	for i := range length {
		t := float64(i) / float64(tl.FPS)
		for next < len(points)-1 && *points[next+1].T <= t {
			next++
		}
		a := points[next]
		b := a
		if next < len(points)-1 {
			b = points[next+1]
		}
		u := 0.0
		if *b.T > *a.T && t > *a.T {
			u = min(1, (t-*a.T)/(*b.T-*a.T))
		}
		f.X[i] = *a.X + (*b.X-*a.X)*u
		f.Y[i] = *a.Y + (*b.Y-*a.Y)*u
	}
	return f, true
}

func first(l []any) any {
	if len(l) == 0 {
		return nil
	}
	return l[0]
}

func last(l []any) any {
	if len(l) == 0 {
		return nil
	}
	return l[len(l)-1]
}

// trackPoints reads and checks a tracker file, relative to the project's directory unless absolute. Its points have
// all three values, finite and within 1e5, and rise in time from 0.
func (r *resolver) trackPoints(p fieldPath, file string) ([]trackPoint, bool) {
	path := file
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.dir, path)
	}
	st, err := os.Stat(path)
	switch {
	case err != nil || !st.Mode().IsRegular():
		r.d.errorf(CodeMediaFile, p, "tracker file %s is not a readable file", file)
		return nil, false
	case st.Size() == 0:
		r.d.errorf(CodeInvalid, p, "tracker file %s is empty; write {\"points\": [{\"t\": 0, \"x\": 100, \"y\": 80}, ...]}", file)
		return nil, false
	case st.Size() > MaxTrackBytes:
		r.d.errorf(CodeInvalid, p, "tracker file %s is %d bytes; the most is %d", file, st.Size(), MaxTrackBytes)
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		r.d.errorf(CodeMediaFile, p, "tracker file %s cannot be read: %v", file, err)
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var tf trackFile
	if err := dec.Decode(&tf); err != nil {
		r.d.errorf(CodeSyntax, p, "tracker file %s is not valid: %v; write {\"points\": [{\"t\": 0, \"x\": 100, \"y\": 80}, ...]}", file, err)
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		r.d.errorf(CodeSyntax, p, "tracker file %s has data after the tracker object", file)
		return nil, false
	}
	if n := len(tf.Points); n < 2 || n > MaxTrackPoints {
		r.d.errorf(CodeInvalid, p, "tracker file %s has %d points; it needs 2 to %d", file, n, MaxTrackPoints)
		return nil, false
	}
	for i, pt := range tf.Points {
		if pt.T == nil || pt.X == nil || pt.Y == nil {
			r.d.errorf(CodeRequired, p, "point %d of tracker file %s needs t, x and y", i, file)
			return nil, false
		}
		switch {
		case !finiteWithin(*pt.T, 0, 1e6):
			r.d.errorf(CodeRange, p, "point %d of tracker file %s has t=%g; t is seconds from the clip's start, from 0", i, file, *pt.T)
			return nil, false
		case !finiteWithin(*pt.X, -1e5, 1e5) || !finiteWithin(*pt.Y, -1e5, 1e5):
			r.d.errorf(CodeRange, p, "point %d of tracker file %s is at (%g, %g); x and y are pixels of the output picture, within 100000", i, file, *pt.X, *pt.Y)
			return nil, false
		case i > 0 && *pt.T <= *tf.Points[i-1].T:
			r.d.errorf(CodeInvalid, p, "point %d of tracker file %s is not later than the point before it; write points in time order", i, file)
			return nil, false
		}
	}
	return tf.Points, true
}

func finiteWithin(v, lo, hi float64) bool { return !math.IsNaN(v) && v >= lo && v <= hi }

// trackCurve fits keys to a value for each frame of a clip: the fewest that keep every frame within TrackTolerance, by
// Douglas-Peucker on the frame and value. It reports false, naming what to change, when MaxTrackKeys is not enough.
func (r *resolver) trackCurve(p fieldPath, file string, values []float64) (Curve, bool) {
	keep := make([]bool, len(values))
	keep[0], keep[len(values)-1] = true, true
	type span struct{ a, b int }
	stack := []span{{0, len(values) - 1}}
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		worst, at := 0.0, -1
		for i := s.a + 1; i < s.b; i++ {
			u := float64(i-s.a) / float64(s.b-s.a)
			if d := math.Abs(values[i] - (values[s.a] + (values[s.b]-values[s.a])*u)); d > worst {
				worst, at = d, i
			}
		}
		if worst <= TrackTolerance {
			continue
		}
		keep[at] = true
		stack = append(stack, span{s.a, at}, span{at, s.b})
	}
	var out Curve
	for i, k := range keep {
		if k {
			out = append(out, Key{Frame: i, Value: values[i], Ease: EaseLinear})
		}
	}
	if len(out) > MaxTrackKeys {
		r.d.errorf(CodeKeyframe, p, "the track in %s needs %d keys to stay within %gpx of its points; the most is %d. Smooth the track or use a shorter clip",
			file, len(out), TrackTolerance, MaxTrackKeys)
		return nil, false
	}
	if len(out) == 2 && out[0].Value == out[1].Value {
		return out[:1], true
	}
	return out, true
}

// moved returns the track as the movement, in pixels, from where the point is at the clip's first frame, plus the offset.
func (f *follow) moved() ([]float64, []float64) {
	x, y := make([]float64, len(f.X)), make([]float64, len(f.Y))
	for i := range f.X {
		x[i], y[i] = f.X[i]-f.X[0]+f.DX, f.Y[i]-f.Y[0]+f.DY
	}
	return x, y
}

// followTransform reads a transform whose x and y follow a tracker file: the clip moves as the point does from the
// clip's first frame, so it rests where it was placed at the start. Scale and rotate are read as usual.
func (r *resolver) followTransform(tl *Timeline, p fieldPath, fields map[string]any, raw any, pc *PlacedClip) bool {
	if _, x := fields["x"]; x {
		r.d.errorf(CodeEffect, p.child("x"), "x and y come from `follow`; leave them out")
		return false
	}
	if _, y := fields["y"]; y {
		r.d.errorf(CodeEffect, p.child("y"), "x and y come from `follow`; leave them out")
		return false
	}
	f, ok := r.follow(tl, p.child("follow"), raw, pc.Length())
	if !ok {
		return false
	}
	file, _ := raw.(map[string]any)["file"].(string)
	x, y := f.moved()
	if pc.X, ok = r.trackCurve(p.child("follow"), file, x); !ok {
		return false
	}
	if pc.Y, ok = r.trackCurve(p.child("follow"), file, y); !ok {
		return false
	}
	for _, f := range []struct {
		name string
		kind valueKind
		to   *Curve
	}{{"scale", factor, &pc.Scale}, {"rotate", degrees, &pc.Rotate}} {
		if v, set := fields[f.name]; set {
			var good bool
			*f.to, good = r.curve(tl, p.child(f.name), v, f.kind, pc.Length())
			ok = ok && good
		}
	}
	return ok
}

// followWindow sets the x and y of a window from a tracker file: the window's centre is on the point, so a window of a
// fixed size follows it. The edges of its box are kept in whole pixels. Only a clip's window can follow.
func (r *resolver) followWindow(tl *Timeline, p fieldPath, fields map[string]any, raw any, win *Window, length int) bool {
	for _, name := range []string{"x", "y"} {
		if _, set := fields[name]; set {
			r.d.errorf(CodeEffect, p.child(name), "x and y come from `follow`; leave them out")
			return false
		}
	}
	if length == 0 {
		r.d.errorf(CodeKeyframe, p.child("follow"), "only a clip's window can follow a track")
		return false
	}
	if len(win.W) > 1 || len(win.H) > 1 {
		r.d.errorf(CodeKeyframe, p.child("follow"), "a window that follows a track has a fixed w and h; write a number of pixels")
		return false
	}
	f, ok := r.follow(tl, p.child("follow"), raw, length)
	if !ok {
		return false
	}
	file, _ := raw.(map[string]any)["file"].(string)
	x, y := make([]float64, length), make([]float64, length)
	for i := range length {
		x[i] = math.Round(f.X[i] + f.DX - win.W[0].Value/2)
		y[i] = math.Round(f.Y[i] + f.DY - win.H[0].Value/2)
	}
	if win.X, ok = r.trackCurve(p.child("follow"), file, x); !ok {
		return false
	}
	win.Y, ok = r.trackCurve(p.child("follow"), file, y)
	return ok
}
