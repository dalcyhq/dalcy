package project

import (
	"regexp"
	"slices"
	"strings"
)

// TextOutline is the stroke around a title's letters, as written.
type TextOutline struct {
	Width int    `yaml:"width"`
	Color string `yaml:"color"`
}

// TextShadow is a hard copy of a title's letters, shifted by X and Y pixels, as written.
type TextShadow struct {
	X     int    `yaml:"x"`
	Y     int    `yaml:"y"`
	Color string `yaml:"color"`
}

// TextBox is a rectangle behind a title, as written. A nil Padding means DefaultBoxPadding.
type TextBox struct {
	Color   string `yaml:"color"`
	Padding *int   `yaml:"padding"`
}

// Limits of the title styling fields, in output pixels. `dalcy guide` prints them from here.
const (
	MaxOutline        = 50
	MaxShadow         = 50
	MaxBoxPadding     = 200
	MaxMargin         = 1000
	DefaultBoxPadding = 12
	DefaultDecorColor = "#000000"
	DefaultPosition   = "middle-center"
)

// Anchor words of `position`: the vertical word, then the horizontal word, joined by `-`.
var (
	PositionVertical   = []string{"top", "middle", "bottom"}
	PositionHorizontal = []string{"left", "center", "right"}
)

// TitleLook is how a text clip's outline, shadow, box and placement resolved. The compiler reads it, not the style.
// Colors are `#RRGGBB` or `#RRGGBBAA`. Vertical is "top", "middle" or "bottom"; Horizontal is "left", "center" or
// "right".
type TitleLook struct {
	OutlineWidth         int
	OutlineColor         string
	ShadowX, ShadowY     int
	ShadowColor          string
	Box                  bool
	BoxColor             string
	BoxPadding           int
	Vertical, Horizontal string
	Margin               int
}

// Styled reports whether any field of the look differs from a plain, centered title.
func (l TitleLook) Styled() bool {
	return l != TitleLook{Vertical: "middle", Horizontal: "center"}
}

var decorColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$`)

// decorColor resolves a color of an outline, shadow or box: `#RRGGBB`, `#RRGGBBAA`, white or black.
func decorColor(s string) (string, bool) {
	switch s {
	case "":
		return DefaultDecorColor, true
	case "white":
		return "#ffffff", true
	case "black":
		return "#000000", true
	}
	return s, decorColorRe.MatchString(s)
}

// titleLook resolves the outline, shadow, box and placement of a text style into pc.Look, and reports problems at sp.
func (r *resolver) titleLook(tl *Timeline, sp fieldPath, s TextStyle, pc *PlacedClip) bool {
	l := TitleLook{Vertical: "middle", Horizontal: "center", Margin: s.Margin}
	ok := true
	bad := func(p fieldPath, format string, args ...any) {
		r.d.errorf(CodeInvalid, p, format, args...)
		ok = false
	}
	color := func(p fieldPath, in string) string {
		c, valid := decorColor(in)
		if !valid {
			bad(p, "invalid color %q; write #RRGGBB, #RRGGBBAA, white or black", in)
		}
		return c
	}
	if o := s.Outline; o != nil {
		op := sp.child("outline")
		if o.Width < 1 || o.Width > MaxOutline {
			bad(op.child("width"), "outline width is in pixels, from 1 to %d", MaxOutline)
		}
		l.OutlineWidth, l.OutlineColor = o.Width, color(op.child("color"), o.Color)
	}
	if h := s.Shadow; h != nil {
		hp := sp.child("shadow")
		switch {
		case h.X == 0 && h.Y == 0:
			bad(hp, "a shadow needs `x` or `y` other than 0, in pixels")
		case h.X < -MaxShadow || h.X > MaxShadow || h.Y < -MaxShadow || h.Y > MaxShadow:
			bad(hp, "shadow offsets are in pixels, from -%d to %d", MaxShadow, MaxShadow)
		}
		l.ShadowX, l.ShadowY, l.ShadowColor = h.X, h.Y, color(hp.child("color"), h.Color)
	}
	if b := s.Box; b != nil {
		bp := sp.child("box")
		l.Box, l.BoxPadding = true, DefaultBoxPadding
		if b.Padding != nil {
			l.BoxPadding = *b.Padding
		}
		if l.BoxPadding < 0 || l.BoxPadding > MaxBoxPadding {
			bad(bp.child("padding"), "box padding is in pixels, from 0 to %d", MaxBoxPadding)
		}
		l.BoxColor = color(bp.child("color"), b.Color)
	}
	if s.Position != "" {
		v, h, found := strings.Cut(s.Position, "-")
		switch {
		case !found || !slices.Contains(PositionVertical, v) || !slices.Contains(PositionHorizontal, h):
			bad(sp.child("position"), "invalid position %q; write two words joined by `-`: %s, then %s, such as bottom-left",
				s.Position, strings.Join(PositionVertical, ", "), strings.Join(PositionHorizontal, ", "))
		default:
			l.Vertical, l.Horizontal = v, h
		}
	}
	if s.Margin < 0 || s.Margin > MaxMargin {
		bad(sp.child("margin"), "margin is in pixels, from 0 to %d", MaxMargin)
	}
	l = l.visible()
	if ok && l.Margin+l.reach() > min(tl.Width, tl.Height)/3 {
		r.d.warnf(CodeInvalid, sp.child("margin"), "margin and decoration take %d pixels from the edge; the title may be pushed off the picture",
			l.Margin+l.reach())
	}
	pc.Look = l
	return ok
}

// visible drops every decoration that draws nothing, as if the user had not written it, so layout and color are
// worked out from what shows: a layer whose color has alpha 0 goes with its width, offset and padding.
func (l TitleLook) visible() TitleLook {
	if invisible(l.OutlineColor) {
		l.OutlineWidth, l.OutlineColor = 0, ""
	}
	if invisible(l.ShadowColor) {
		l.ShadowX, l.ShadowY, l.ShadowColor = 0, 0, ""
	}
	if invisible(l.BoxColor) {
		l.Box, l.BoxColor, l.BoxPadding = false, "", 0
	}
	return l
}

// invisible reports whether a `#RRGGBBAA` color has alpha 0.
func invisible(c string) bool {
	return len(c) == 9 && c[7:] == "00"
}

// reach is how far the outline, box and shadow draw past the letters, at most, on any side.
func (l TitleLook) reach() int {
	pad := l.OutlineWidth
	if l.Box {
		pad = max(pad, l.BoxPadding)
	}
	return pad + max(abs(l.ShadowX), abs(l.ShadowY))
}

func abs(n int) int {
	return max(n, -n)
}
