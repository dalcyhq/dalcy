package project

// Sharpen holds the values of a `sharpen` effect: an unsharp mask on the luma, with a square matrix Size pixels
// wide and the given Amount.
type Sharpen struct {
	Amount float64
	Size   int
}

// Sharpen limits: the unsharp filter takes an odd matrix size from 3 to 23.
const (
	MinSharpenAmount = 0.1
	MaxSharpenAmount = 5
	MinSharpenSize   = 3
	MaxSharpenSize   = 23
	DefaultSharpSize = 5
)

// MaxBlur is the largest blur radius in pixels, which gblur's sigma allows with room to spare.
const MaxBlur = 200

var sigma = valueKind{read: number, min: 0, max: MaxBlur, want: "a blur radius in pixels from 0 to 200"}

// blur reads `blur: {radius}`; the radius is a number or a list of keys.
func (r *resolver) blur(tl *Timeline, p fieldPath, fields map[string]any, length int) (Grade, bool) {
	v, set := fields["radius"]
	if !r.onlyFields(p, fields, fieldSets["blur"]...) || !set {
		if !set {
			r.d.errorf(CodeRequired, p.child("radius"), "blur takes a radius in pixels")
		}
		return Grade{}, false
	}
	c, ok := r.curve(tl, p.child("radius"), v, sigma, length)
	if !ok {
		return Grade{}, false
	}
	for _, k := range c {
		if k.Value > 0 {
			return Grade{Blur: c}, true
		}
	}
	r.d.errorf(CodeEffect, p.child("radius"), "every radius is 0, so the blur changes nothing")
	return Grade{}, false
}

// sharpen reads `sharpen: {amount, size}`.
func (r *resolver) sharpen(p fieldPath, fields map[string]any) (Grade, bool) {
	if !r.onlyFields(p, fields, fieldSets["sharpen"]...) {
		return Grade{}, false
	}
	s := &Sharpen{Size: DefaultSharpSize}
	amount, good := number(fields["amount"])
	if !good || amount < MinSharpenAmount || amount > MaxSharpenAmount {
		r.d.errorf(CodeEffect, p.child("amount"), "write an amount from %g to %d", MinSharpenAmount, MaxSharpenAmount)
		return Grade{}, false
	}
	s.Amount = amount
	if v, set := fields["size"]; set {
		n, isNum := number(v)
		size := int(n)
		if !isNum || float64(size) != n || size < MinSharpenSize || size > MaxSharpenSize || size%2 == 0 {
			r.d.errorf(CodeEffect, p.child("size"), "write an odd whole size from %d to %d", MinSharpenSize, MaxSharpenSize)
			return Grade{}, false
		}
		s.Size = size
	}
	return Grade{Sharpen: s}, true
}

// mosaic reads `mosaic: {size}`; the optional mask limits pixelation to a matte or window.
func (r *resolver) mosaic(p fieldPath, fields map[string]any) (Grade, bool) {
	if !r.onlyFields(p, fields, fieldSets["mosaic"]...) {
		return Grade{}, false
	}
	size, ok := number(fields["size"])
	n := int(size)
	if !ok || float64(n) != size || n < 8 || n > 128 {
		r.d.errorf(CodeEffect, p.child("size"), "write a whole block size from 8 to 128 pixels")
		return Grade{}, false
	}
	return Grade{Mosaic: n}, true
}
