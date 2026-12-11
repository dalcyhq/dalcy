package project

import (
	"fmt"
	"math"
	"slices"
)

// Level holds a clockwise rotation to apply and the crop in source pixels.
type Level struct {
	Rotate float64
	W, H   int
}

// LevelSource checks whether the clip can be leveled before fitting its picture.
func LevelSource(tl *Timeline, id string) (*PlacedClip, error) {
	for _, track := range tl.Tracks {
		for _, c := range track.Clips {
			if id != "" && c.ID == id {
				return levelSource(tl, track.Kind, c)
			}
		}
	}
	return nil, fmt.Errorf("no clip has id %q", id)
}

func levelSource(tl *Timeline, kind string, c *PlacedClip) (*PlacedClip, error) {
	switch {
	case tl.Output.Copy:
		return nil, fmt.Errorf("level needs a project that renders with encoding")
	case kind != KindVideo || c.Kind != ClipMedia:
		return nil, fmt.Errorf("clip %q plays no source video", c.ID)
	case c.Info.Video.SAR != "" && c.Info.Video.SAR != "1:1" && c.Info.Video.SAR != "N/A",
		c.Info.Video.Rotation%90 != 0:
		return nil, fmt.Errorf("level needs square pixels and a quarter-turn or no display rotation")
	case c.Stabilize != nil || c.VideoDenoise != nil || c.Smooth ||
		c.ShapeMask != nil || c.Key != nil || slices.ContainsFunc(c.Grades, func(g Grade) bool { return g.Mask != nil }):
		return nil, fmt.Errorf("clip %q cannot combine level with stabilize, video denoise, smooth, a mask or a key", c.ID)
	case c.Level != nil:
		return nil, fmt.Errorf("clip %q already has a clip.level op", c.ID)
	}
	return c, nil
}

func (r *resolver) level(tl *Timeline, p fieldPath, o Op) (Step, bool) {
	if o.Rotate == nil || !(math.Abs(*o.Rotate) <= 45) || o.From != "" || o.To != "" || o.Effects != nil || o.Rect != nil {
		r.d.errorf(CodeInvalid, p, "clip.level takes id and rotate, between -45 and 45 degrees")
		return Step{}, false
	}
	c, err := LevelSource(tl, o.ID)
	if err != nil {
		r.d.errorf(CodeInvalid, p, "%v", err)
		return Step{}, false
	}
	w, h := c.Info.Video.DisplaySize()
	s, cos := math.Sincos(math.Abs(*o.Rotate) * math.Pi / 180)
	aspect := float64(tl.Width) / float64(tl.Height)
	// Map crop corners back into the source and allow one pixel at each edge for interpolation and centering.
	height := min(float64(w-2)/(aspect*cos+s), float64(h-2)/(aspect*s+cos), float64(w-2)/aspect, float64(h-2))
	cw, ch := int(height*aspect)/2*2, int(height)/2*2
	if cw < 2 || ch < 2 {
		r.d.errorf(CodeRange, p, "the upright crop needs at least 2 pixels on each side")
		return Step{}, false
	}
	c.Level = &Level{Rotate: *o.Rotate, W: cw, H: ch}
	if cw < tl.Width || ch < tl.Height {
		r.d.warnf(CodeRange, p, "clip %q needs upscaling from the %dx%d upright crop to %dx%d",
			o.ID, cw, ch, tl.Width, tl.Height)
	}
	return Step{LevelClip: c}, true
}
