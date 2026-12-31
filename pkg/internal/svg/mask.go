package svg

import (
	"fmt"

	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// maxMaskChain caps the mask elements one mask's content reaches through
// the masks of its own children: what nests deeper is drawn unmasked, with a
// warning. Anti-DoS guard, not spec-mandated: each mask nests the
// transparency groups of a page deeper, which the typeset model bounds
// ([limits.MaxGroupDepth]), and a mask inside a mask is rare.
const maxMaskChain = 8

// mask returns the soft mask the mask element of id gives an element whose
// bounding box is what box returns, in its user space (CSS Masking 1, 7.1;
// SVG 1.1, 14.4): the content of the mask element clipped to its region, x, y,
// width and height in maskUnits, objectBoundingBox by default at -10%, -10%,
// 120% and 120%; its content in maskContentUnits, userSpaceOnUse by default;
// by luminance unless its mask-type is alpha. found reports an id that names a
// mask element and is not already being drawn; a mask whose region is empty
// masks everything out.
func (r *renderer) mask(id string, box func() bbox) (m *typeset.SoftMask, found bool) {
	me := r.d.server(id)
	if me == nil || me.Data != "mask" || r.loops(r.masking[me]) {
		return nil, false
	}
	if r.loops(len(r.masking) >= maxMaskChain) {
		r.d.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("the content of masks nested deeper than %d is drawn unmasked", maxMaskChain))
		return nil, false
	}
	ms := r.styleOf(me)
	kind := typeset.MaskLuminosity
	if ms.maskAlpha {
		kind = typeset.MaskAlpha
	}
	empty := &typeset.SoftMask{Kind: kind}
	bboxRegion := attrOf(me, "maskUnits") != "userSpaceOnUse"
	bboxContent := attrOf(me, "maskContentUnits") == "objectBoundingBox"
	var b bbox
	if bboxRegion || bboxContent {
		b = box()
	}
	w, h := b.x1-b.x0, b.y1-b.y0
	hasBox := b.ok && numeric.Positive(w) && numeric.Positive(h)
	region := func(k string, a axis, def string) float64 {
		l, ok := parseLength(attrOf(me, k))
		if _, set := attrOK(me, k); !set || !ok {
			l, _ = parseLength(def)
		}
		if !bboxRegion {
			return l.resolve(r.lc(ms), a)
		}
		v := l.v
		if l.u == unitPercent {
			v /= 100
		}
		if a == axisX {
			return b.x0 + float64(v*w)
		}
		return b.y0 + float64(v*h)
	}
	if bboxRegion && !hasBox {
		return empty, true
	}
	x, y := region("x", axisX, "-10%"), region("y", axisY, "-10%")
	rw, rh := region("width", axisX, "120%"), region("height", axisY, "120%")
	if bboxRegion {
		rw, rh = rw-b.x0, rh-b.y0
	}
	if !(rw > 0) || !(rh > 0) {
		return empty, true
	}
	cm := identity
	if bboxContent {
		if !hasBox {
			return empty, true
		}
		cm = typeset.Matrix{A: w, D: h, E: b.x0, F: b.y0}
	}
	if r.masking == nil {
		r.masking = map[*html.Node]bool{}
	}
	r.masking[me] = true
	defer delete(r.masking, me)
	content := r.contentOf(me, ms, cm, 1, 0, cm)
	if len(content) == 0 {
		return empty, true
	}
	clip := &typeset.Path{Ops: typeset.RectOps(typeset.Rect{X: x, Y: y, Width: rw, Height: rh}), Fill: &typeset.Fill{}}
	r.hold(1, groupHeld(clip))
	return &typeset.SoftMask{Kind: kind, Content: []typeset.Fragment{&typeset.Group{Clip: clip, Opacity: 1, Content: content}}}, true
}
