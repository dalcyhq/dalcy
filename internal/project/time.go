package project

import (
	"fmt"
	"math"
	"math/big"
	"strings"
)

// Time is a parsed time value: seconds (`2.5s`) or frames at output.fps (`60f`).
type Time struct {
	text    string
	seconds *big.Rat // set for seconds
	frames  int64    // used when seconds is nil
}

// ParseTime parses `<decimal>s` or `<integer>f`. A bare number is an error, because it could mean either unit.
func ParseTime(s string) (Time, error) {
	t := strings.TrimSpace(s)
	switch {
	case t == "":
		return Time{}, fmt.Errorf("empty time; write seconds (2.5s) or frames (60f)")
	case strings.HasSuffix(t, "s"):
		r, ok := new(big.Rat).SetString(strings.TrimSuffix(t, "s"))
		if !ok || !isDecimal(strings.TrimSuffix(t, "s")) {
			return Time{}, fmt.Errorf("invalid time %q; write seconds as a decimal number, such as 2.5s", s)
		}
		if r.Sign() < 0 {
			return Time{}, fmt.Errorf("negative time %q", s)
		}
		return Time{text: t, seconds: r}, nil
	case strings.HasSuffix(t, "f"):
		r, ok := new(big.Rat).SetString(strings.TrimSuffix(t, "f"))
		if !ok || !r.IsInt() || !isDecimal(strings.TrimSuffix(t, "f")) {
			return Time{}, fmt.Errorf("invalid time %q; write frames as a whole number, such as 60f", s)
		}
		if r.Sign() < 0 {
			return Time{}, fmt.Errorf("negative time %q", s)
		}
		if !r.Num().IsInt64() {
			return Time{}, fmt.Errorf("time %q is too large", s)
		}
		return Time{text: t, frames: r.Num().Int64()}, nil
	default:
		return Time{}, fmt.Errorf("time %q has no unit; write seconds (%ss) or frames (%sf)", s, t, t)
	}
}

// isDecimal reports whether s is a plain decimal number (digits with at most one point), so that forms big.Rat
// also accepts, such as "1/2" or "1e3", are rejected.
func isDecimal(s string) bool {
	s = strings.TrimPrefix(s, "-")
	if s == "" {
		return false
	}
	seenDigit, seenPoint := false, false
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9':
			seenDigit = true
		case c == '.' && !seenPoint:
			seenPoint = true
		default:
			return false
		}
	}
	return seenDigit
}

// String returns the time as written.
func (t Time) String() string { return t.text }

// Frame converts t to a whole frame number at fps frames per second. A time between two frames is rounded to the
// nearest frame, halfway cases up; onGrid reports whether no rounding was needed. A frame number past the int64
// range reads as math.MaxInt64, so callers that bound the frame refuse it instead of seeing a wrapped value.
func (t Time) Frame(fps int) (int64, bool) {
	if t.seconds == nil {
		return t.frames, true
	}
	x := new(big.Rat).Mul(t.seconds, new(big.Rat).SetInt64(int64(fps)))
	if x.IsInt() {
		return saturate(x.Num()), true
	}
	// floor(x + 1/2) for x >= 0
	x.Add(x, big.NewRat(1, 2))
	return saturate(new(big.Int).Quo(x.Num(), x.Denom())), false
}

// saturate returns n, or math.MaxInt64 when n does not fit in an int64.
func saturate(n *big.Int) int64 {
	if !n.IsInt64() {
		return math.MaxInt64
	}
	return n.Int64()
}

// ParseSpan parses `A-B`, a range of two times such as `10s-15s` or `240f-360f`.
func ParseSpan(s string) (Time, Time, error) {
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return Time{}, Time{}, fmt.Errorf("invalid range %q; write START-END, such as 10s-15s", s)
	}
	from, err := ParseTime(a)
	if err != nil {
		return Time{}, Time{}, fmt.Errorf("range %q: %w", s, err)
	}
	to, err := ParseTime(b)
	if err != nil {
		return Time{}, Time{}, fmt.Errorf("range %q: %w", s, err)
	}
	return from, to, nil
}

// Seconds returns t in seconds. A time written in frames needs fps; with fps 0 ok is false for it.
func (t Time) Seconds(fps int) (float64, bool) {
	if t.seconds != nil {
		f, _ := t.seconds.Float64()
		return f, true
	}
	if fps <= 0 {
		return 0, false
	}
	return float64(t.frames) / float64(fps), true
}
