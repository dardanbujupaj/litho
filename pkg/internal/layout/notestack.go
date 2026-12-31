package layout

import "github.com/gotenberg/litho/pkg/internal/css"

// This file spares the footnote bodies called in columns most of their
// layouts. A column set lays all its content out again for the footnote
// areas its calls change and for each height that balancing tries, and
// places every body again each time. The bodies of a document mostly stack:
// each adds its own height to an area, whatever the bodies around it, so
// one layout of each measures every area they make.

// stackedBody is what the footnote areas know of the body of a call in
// columns: whether it stacks, and its height once measured.
type stackedBody struct {
	stacks, measured bool
	h                float64
}

// noteStack is how the bodies that stack fill an area of one style and
// width: edges is what the area takes around them and gap what it takes
// between two of them. first is the first call met in columns, whose body
// the others are compared with.
type noteStack struct {
	first            *box
	w                float64
	st               *css.Style
	edges, gap       float64
	measured, gapped bool
}

// meet records the call, in columns, the first time the layout reaches it.
func (e *engine) meet(call *box) {
	f := e.foot
	if _, ok := f.order[call]; ok {
		return
	}
	if f.order == nil {
		f.order, f.stack.first = map[*box]int{}, call
	}
	f.order[call] = len(f.bodies)
	first := f.stack.first.fnBody
	f.bodies = append(f.bodies, stackedBody{stacks: stacks(call.fnBody) && sameEdge(call.fnBody, first, firstKid) && sameEdge(call.fnBody, first, lastKid)})
	e.charge(areaMemoCost, "footnote areas")
}

// allStack reports whether the body of every call of calls stacks in the
// footnote area of page p: the area, one column wide, is then as tall
// whatever their order.
func (e *engine) allStack(p int, calls []*box) bool {
	f := e.foot
	for _, c := range calls {
		if i, ok := f.order[c]; !ok || !f.bodies[i].stacks {
			return false
		}
	}
	return e.areaSet(p, calls) == nil
}

// stackedHeight returns the height of the footnote area of page p, styled
// st, holding the bodies of calls, from the height of each. It returns false
// for bodies that do not stack, for an area whose height is not that of its
// content, and for one of another width or style than the first area it
// measured.
func (e *engine) stackedHeight(p int, calls []*box, st *css.Style) (float64, bool) {
	f := e.foot
	s := &f.stack
	if len(calls) == 0 || !e.allStack(p, calls) || st.Columns.Multicol() ||
		st.Height.Kind != css.Auto || st.MinHeight != css.Pts(0) || st.MaxHeight.Kind != css.None {
		return 0, false
	}
	if s.st == nil {
		s.w, s.st = e.areaW(p), st
	}
	if s.st != st || s.w != e.areaW(p) {
		return 0, false
	}
	sum := 0.0
	for _, c := range calls {
		b := &f.bodies[f.order[c]]
		if !b.measured {
			h := e.areaHeightOf(p, []*box{c}, st)
			b.h, b.measured = c.fnBody.borderH(), true
			if b.h <= eps {
				// The margins of a body of no height collapse through it.
				b.stacks = false
				return 0, false
			}
			if !s.measured {
				s.edges, s.measured = h-b.h, true
			}
		}
		sum += b.h
	}
	if len(calls) > 1 && !s.gapped {
		h := e.areaHeightOf(p, calls[:2], st)
		s.gap, s.gapped = h-s.edges-f.bodies[f.order[calls[0]]].h-f.bodies[f.order[calls[1]]].h, true
	}
	return s.edges + sum + float64(float64(len(calls)-1)*s.gap), true
}

// stacks reports whether the body b takes the same height in an area
// whatever the bodies around it: a block of blocks and text in the flow, no
// float of which reaches the next body, and no line of which leaves its
// slack out of the area ([writerNoteSlack]).
func stacks(b *box) bool {
	return !b.inline && inFlow(b)
}

// inFlow reports whether b and all it holds are text and blocks in the
// flow, none with the line rules of Writer.
func inFlow(b *box) bool {
	if b.float != css.FloatNone || b.abs || b.flex != nil || b.tpart != partNone || isMulticol(b) || b.st.WriterLines {
		return false
	}
	for _, k := range b.kids {
		if !inFlow(k) {
			return false
		}
	}
	return true
}

// sameEdge reports whether a and b, and the blocks along the edge of each
// that kid follows, have the same styles, so that the margins of a and of b
// collapse alike with those around them.
func sameEdge(a, b *box, kid func(*box) *box) bool {
	for a != nil && b != nil && a.st == b.st {
		a, b = kid(a), kid(b)
	}
	return a == nil && b == nil
}

// firstKid returns the first block of b, nil for none.
func firstKid(b *box) *box {
	if b.inlineKids || len(b.kids) == 0 {
		return nil
	}
	return b.kids[0]
}

// lastKid returns the last block of b, nil for none.
func lastKid(b *box) *box {
	if b.inlineKids || len(b.kids) == 0 {
		return nil
	}
	return b.kids[len(b.kids)-1]
}

// with returns the calls of the area fp of page p and call, which the area
// does not hold. A call goes last, but a call in columns whose area stacks goes
// before the calls the layout reaches after it, whose bodies an earlier
// layout of the columns left on the page.
func (e *engine) with(p int, fp *footPage, call *box) []*box {
	f := e.foot
	at := len(fp.calls)
	if n, ok := f.order[call]; ok && fp.split == nil && f.bodies[n].stacks && e.allStack(p, fp.calls) {
		for at > 0 && f.order[fp.calls[at-1]] > n {
			at--
		}
	}
	calls := make([]*box, 0, len(fp.calls)+1)
	return append(append(append(calls, fp.calls[:at]...), call), fp.calls[at:]...)
}

// stays reports whether the body of call, a call in columns whose line,
// laid out again, spans top to bottom in the page flow, keeps its place
// without the area being measured: its page holds the body, in an area that
// stacks and leaves the line its room.
func (e *engine) stays(call *box, top, bottom float64) bool {
	f := e.foot
	p, ok := f.where[call]
	if !ok || p < 0 || p >= len(f.pages) || call.note || e.pageOf(top+eps) != p {
		return false
	}
	fp := &f.pages[p]
	if fp.endBy == call || fp.split != nil || fp.cont != nil || !e.allStack(p, fp.calls) {
		return false
	}
	if d, ok := f.deferred[call]; ok && d == p {
		return false
	}
	for _, n := range f.pending {
		if n.from < p {
			return false
		}
	}
	_, ah := e.box(p).Area()
	if _, ok := specMax(e.areaStyle(p).MaxHeight, ah); ok {
		return false
	}
	return max(bottom-e.pageTop(p), 0)+fp.h+fp.nh <= ah+eps
}
