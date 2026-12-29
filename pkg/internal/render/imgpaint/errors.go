package imgpaint

import "errors"

// ErrBadMask reports a mask that cannot be applied: an [Alpha] plane or a
// colour key with a non-positive size, a plane with too few values, a colour
// key past its pixel budget or with a component count, ranges or depth it
// cannot take, or a /Matte that is not an sRGB triple beside a soft mask.
var ErrBadMask = errors.New("bad image mask")

// ErrBadClip reports a clip that does not fit its canvas: its size differs
// from the canvas's or, with [Params.ClipRect] set, from the rectangle's, or
// the rectangle leaves the canvas.
var ErrBadClip = errors.New("clip and canvas sizes differ")
