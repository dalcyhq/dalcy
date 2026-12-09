package project

// shapeMask reads `shape_mask: {shape, x, y, w, h, feather, invert}` of a clip: a window of the clip's own picture that
// the picture is kept in, so that what lies outside it is transparent and shows the layers below. Its fields are those of
// a garbage matte, and its window is placed and keyed as a mask window is.
func (r *resolver) shapeMask(tl *Timeline, p fieldPath, fields map[string]any, pc *PlacedClip) bool {
	if !r.onlyFields(p, fields, fieldSets["shape_mask"]...) {
		return false
	}
	switch {
	case pc.Kind != ClipMedia || pc.Info == nil || pc.Info.Video == nil:
		r.d.errorf(CodeEffect, p, "shape_mask needs a clip of a video file; an image, text or color clip has no picture to cut")
		return false
	case pc.Info.Video.HasAlpha():
		r.d.errorf(CodeEffect, p, "clip %s plays %s, which has an alpha channel (%s); shape_mask works on opaque video only",
			pc.Name(), pc.Media, pc.Info.Video.PixFmt)
		return false
	}
	m, ok := r.invertWindow(tl, p, fields, pc.Length(), "shape_mask")
	if !ok {
		return false
	}
	pc.ShapeMask = m
	return true
}
