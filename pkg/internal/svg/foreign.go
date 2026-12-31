package svg

import (
	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// foreign draws a foreignObject element n, styled st (SVG 2, 5.9): its
// content, which [Options.Foreign] lays out in a box at x and y of width
// by height, both 0 by default, which disables it, under the element's
// transform, opacity, clip, mask and filter, and clipped to the box unless
// its overflow is visible (SVG 2, the user agent style sheet).
func (r *renderer) foreign(n *html.Node, st *style, s sink) {
	x := r.length(n, "x", st, axisX, 0)
	y := r.length(n, "y", st, axisY, 0)
	w := r.length(n, "width", st, axisX, 0)
	h := r.length(n, "height", st, axisY, 0)
	if !numeric.Positive(w) || !numeric.Positive(h) || !st.visible {
		return
	}
	box := bbox{x0: x, y0: y, x1: x + w, y1: y + h, ok: true}
	r.mark(s, box, nil)
	inner, done := r.open(s, n, st, &box)
	defer done()
	if inner.alpha <= 0 {
		return
	}
	var clip *typeset.Path
	if !st.overflowOK {
		clip = &typeset.Path{Ops: typeset.RectOps(typeset.Rect{X: 0, Y: 0, Width: float64(w * ptPerPx), Height: float64(h * ptPerPx)}), Fill: &typeset.Fill{}}
	}
	frags, links := r.d.opts.Foreign(r.ctx, n, w*ptPerPx, h*ptPerPx)
	r.foreignLinks(inner, links, x, y, w, h, clip != nil)
	if len(frags) == 0 {
		return
	}
	m := scale(1/ptPerPx, 1/ptPerPx).Then(typeset.Translate(x, y).Then(inner.pending))
	r.emitGroup(inner, &typeset.Group{Transform: m, Clip: clip, Opacity: inner.alpha, Content: frags})
}

// emitGroup adds the group g, in the coordinates of the sink's container,
// to the sink. What it holds is charged for each instance of a marker, a use
// or a pattern cell, which repeats it.
func (r *renderer) emitGroup(s sink, g *typeset.Group) {
	if !r.hold(1, typeset.FragmentCost(g)) {
		return
	}
	s.c.out = append(s.c.out, g)
	s.c.last = nil
}
