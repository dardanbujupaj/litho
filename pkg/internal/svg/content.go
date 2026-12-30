package svg

import (
	"golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// contentKey names what an element that paints other elements, a marker, a
// pattern or a mask, draws of its children: they are drawn alike wherever
// the transform to the coordinates of their container, the viewport, the
// opacity folded into their colors and the room for groups are.
type contentKey struct {
	el     *html.Node
	m      typeset.Matrix
	vw, vh float64
	alpha  float64
	nest   int
}

// content is what the children of an element draw, and what it costs the
// budget each time it is used again, 0 until it is.
type content struct {
	out  []typeset.Fragment
	cost int64
}

// contentOf returns what the children of n, styled st, draw through the
// transform m in a container of their own, at the opacity alpha and the
// nesting nest, their user space mapped to the root's by ctm. They are
// drawn once for all the shapes, and all the vertices, that ask for the
// same: each use is charged what it draws, since whoever writes the drawing
// meets it as often.
//
// Two contents are drawn again at each use: one a stroke in the host's
// coordinates makes depend on where it lands, and one that leads back to an
// element being drawn, which another use may draw. Where nothing leads back,
// nothing does from any other place either: an element that is being drawn
// there and that the content reaches would have led to n again.
func (r *renderer) contentOf(n *html.Node, st *style, m typeset.Matrix, alpha float64, nest int, ctm typeset.Matrix) []typeset.Fragment {
	k := contentKey{el: n, m: m, vw: r.vw, vh: r.vh, alpha: alpha, nest: nest}
	if c := r.contents[k]; c != nil {
		if c.cost == 0 {
			c.cost = typeset.ContentCost(c.out)
		}
		if !r.hold(1, c.cost) {
			return nil
		}
		return c.out
	}
	hosted, looped := r.hostUsed, r.looped
	r.hostUsed, r.looped = false, false
	c := &container{}
	r.children(n, st, sink{c: c, pending: m, nest: nest, alpha: alpha, ctm: ctm})
	if !r.hostUsed && !r.looped && r.pass(1, contentCost) {
		if r.contents == nil {
			r.contents = map[contentKey]*content{}
		}
		r.contents[k] = &content{out: c.out}
	}
	r.hostUsed, r.looped = r.hostUsed || hosted, r.looped || looped
	return c.out
}

// contentCost is one content a rendering keeps, its fragments aside, which
// the drawing holds, and its map entry.
const contentCost = 256
