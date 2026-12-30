package layout

import (
	"fmt"
	"math"
	"math/bits"
	"sort"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// checkPage reports a page box whose size or margins [Layout] cannot lay
// out on: each side within 14,400 points, or within fitted, when positive,
// for a page sized from its content ([Options.FittedLimit]).
func checkPage(pb PageBox, fitted float64) error {
	limit := float64(maxPageSide)
	if fitted > limit {
		limit = fitted
	}
	if !numeric.Finite(pb.Width) || !numeric.Finite(pb.Height) || pb.Width <= 0 || pb.Height <= 0 || pb.Width > limit || pb.Height > limit {
		return fmt.Errorf("%w: page of %v by %v points", ErrInvalidOptions, pb.Width, pb.Height)
	}
	if !numeric.Finite(pb.Bleed) || pb.Bleed < 0 || pb.Width+2*pb.Bleed > limit || pb.Height+2*pb.Bleed > limit {
		return fmt.Errorf("%w: bleed of %v points on a page of %v by %v", ErrInvalidOptions, pb.Bleed, pb.Width, pb.Height)
	}
	for _, m := range pb.Margin {
		if !numeric.Finite(m) || m < 0 {
			return fmt.Errorf("%w: page margin %v", ErrInvalidOptions, m)
		}
	}
	if w, h := areaOf(pb); w <= 0 || h <= 0 {
		return fmt.Errorf("%w: margins leave a page area of %v by %v points", ErrInvalidOptions, w, h)
	}
	if err := checkFrame(pb); err != nil {
		return err
	}
	return checkFootnoteRule(pb)
}

// areaOf returns the size of the page area of pb.
func areaOf(pb PageBox) (float64, float64) {
	return pb.Width - pb.Margin[css.Left] - pb.Margin[css.Right], pb.Height - pb.Margin[css.Top] - pb.Margin[css.Bottom]
}

// geometry is where the pages cut the flow. The flow is one column as wide
// as the first page's area; page k shows the slice from tops[k] to
// tops[k+1]. With every page alike (no [Options.PageAt]) the cuts fall
// every page area height and nothing is stored.
type geometry struct {
	e *engine
	// boxes are the page boxes resolved so far, tops the flow positions of
	// their tops followed by the bottom of the last: len(tops) is
	// len(boxes)+1. Both stay empty without PageAt.
	boxes []PageBox
	tops  []float64
	// infos are the pages the boxes were resolved for, by
	// [Options.PageFor].
	infos []PageInfo
}

// init sets up the geometry of e, whose first page box is first.
func (g *geometry) init(e *engine, first PageBox) {
	g.e = e
	if e.opts.PageAt == nil && e.opts.PageFor == nil && e.foot == nil {
		return
	}
	g.boxes = []PageBox{first}
	g.tops = []float64{0, e.usableH(0, first, 0)}
	g.infos = []PageInfo{e.infoOf(0)}
}

// varies reports pages that differ from one another.
func (g *geometry) varies() bool { return g.tops != nil }

// grow resolves one more page box, reporting false past the page cap or
// once the layout failed. A box out of range fails the layout.
func (g *geometry) grow() bool {
	e := g.e
	n := len(g.boxes)
	if n > e.maxPages || e.err != nil {
		return false
	}
	info := e.infoOf(n)
	pb := e.opts.Page
	switch {
	case e.opts.PageFor != nil:
		pb = e.opts.PageFor(info)
	case e.opts.PageAt != nil:
		pb = e.opts.PageAt(n)
	}
	if err := checkPage(pb, e.opts.FittedLimit); err != nil {
		e.fail(fmt.Errorf("page %d: %w", n+1, err))
		return false
	}
	g.boxes = append(g.boxes, pb)
	g.tops = append(g.tops, g.tops[n]+e.usableH(n, pb, g.tops[n]))
	g.infos = append(g.infos, info)
	return true
}

// resync drops the page boxes from the first one, page from or one after
// it, resolved for a page whose name, blankness or groups have changed
// since, the caller having changed those of no page before from: they
// resolve again as the layout reaches them. The pages before keep their
// boxes, so every flow position above the first dropped page's top keeps
// its page.
func (g *geometry) resync(from int) {
	if g.e == nil || g.e.opts.PageFor == nil {
		return
	}
	for i := max(from, 1); i < len(g.infos); i++ {
		if !sameInfo(g.e.infoOf(i), g.infos[i]) {
			g.boxes, g.infos, g.tops = g.boxes[:i], g.infos[:i], g.tops[:i+1]
			return
		}
	}
}

// isRight reports whether page p is a right page: the first page is a
// right page when the root's direction is left to right, a left page
// otherwise, and the sides alternate (CSS Page 3, 4.3.2);
// [Options.OtherSideFirst] starts on the other side.
func (e *engine) isRight(p int) bool {
	return (p%2 == 0) != (e.rtlRoot != e.opts.OtherSideFirst)
}

// box returns the page box of page p.
func (e *engine) box(p int) PageBox {
	g := &e.geom
	if !g.varies() {
		return e.opts.Page
	}
	for p >= len(g.boxes) {
		if !g.grow() {
			break
		}
	}
	return g.boxes[min(max(p, 0), len(g.boxes)-1)]
}

// areaW returns the page area width of page p.
func (e *engine) areaW(p int) float64 {
	if !e.geom.varies() {
		return e.pageW
	}
	w, _ := areaOf(e.box(p))
	return w
}

// areaH returns the page area height of page p.
func (e *engine) areaH(p int) float64 {
	if e.cols != nil {
		return e.cols.height(p)
	}
	if !e.geom.varies() {
		return e.pageH
	}
	_, h := areaOf(e.box(p))
	return h
}

// overflowRight returns the right edge of the scrollable overflow of the
// root box rb, from the left edge of the first page's area (CSS Overflow
// 3, 2.2): the border box of every box laid out, the line contents of
// every block container, without descending into a box that clips its
// overflow. The box whose overflow went to the viewport does not clip its
// own content (CSS Overflow 3, 3.3), so the page area's overflow counts it
// all. A border box without area adds nothing unless content in flow
// overflows it, as Chromium unites the overflow rectangles: an empty block
// widens nothing, nor does the anonymous block of the white space between
// two blocks, which makes no box (CSS 2.1, 9.2.2.1).
//
// When the pages differ in width, what a page holds counts in proportion
// to that page's area width, scaled to the first page's: the content a
// wider named page holds is no overflow, and Chromium prints such a page
// without shrinking the document. A box counts on the page its top is on,
// and one of a fixed width on every page it reaches, where a box that
// follows the page area takes the width of each. The walk keeps its own
// stack: the tree is as deep as the document.
//
// # Corpus evidence
//
//   - probe, html: Chromium 156 prints at full size a 400pt wide page with
//     a block, an image, a table, a float, an absolutely positioned box or
//     a flex item 500pt wide and 0 high, or 0 wide past the right edge, and
//     shrinks it for the same block 5pt high, or 0 high with text, a float
//     or a block in it, but not with an absolutely positioned box alone in
//     it. An inline block 500pt wide and 0 high shrinks it: the line counts.
//   - probe, html: Chromium 156 shrinks by 1.5 a document of a 600pt and a
//     300pt wide named page whose body, or a div around both, has a width or
//     a min-width of 600pt, and prints it at full size when the width is
//     auto or 100%, or the min-width 100pt.
func (e *engine) overflowRight(rb *box) float64 {
	vp := viewportBox(rb)
	right := 0.0
	var narrow narrowest
	// count adds the rectangle from x0, y0 to x1, y1 moved by m, on every
	// page it reaches when through is set, else on the one its top is on.
	count := func(m typeset.Matrix, x0, y0, x1, y1 float64, through bool) {
		corners := [...]typeset.Point{{X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y0}, {X: x0, Y: y1}}
		turned := corners[:]
		if m.B == 0 && m.C == 0 {
			turned = corners[:2]
		}
		edge, top, bottom := math.Inf(-1), math.Inf(1), math.Inf(-1)
		for _, q := range turned {
			edge = max(edge, float64(m.A*q.X)+float64(m.C*q.Y)+m.E)
			y := float64(m.B*q.X) + float64(m.D*q.Y) + m.F
			top, bottom = min(top, y), max(bottom, y)
		}
		if e.geom.varies() {
			p := e.pageOf(top)
			w := e.areaW(p)
			if through {
				w = min(w, narrow.of(&e.geom, p, bottom))
			}
			if w > 0 {
				edge = edge / w * e.pageW
			}
		}
		right = max(right, clamp(edge))
	}
	// Each box counts where its relative offsets and transforms and its
	// ancestors' put it (CSS Overflow 3, 2.2: a transformed box adds its
	// transformed border box; CSS Position 3, 3.1: a relatively
	// positioned box moves with its overflow), as Chromium measures it.
	type entry struct {
		b *box
		m typeset.Matrix
		// rigid reports a box in a box of a fixed width.
		rigid bool
		// flat is the nearest box without area around b, in flow.
		flat *flatBox
	}
	// fill counts the boxes without area from f up: content overflows them.
	fill := func(f *flatBox) {
		for ; f != nil && !f.counted; f = f.up {
			f.counted = true
			count(f.m, f.b.x, f.b.y, f.b.x+f.b.borderW(), f.b.y+f.b.borderH(), f.rigid)
		}
	}
	stack := []entry{{b: rb, m: typeset.Identity}}
	for len(stack) > 0 {
		en := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		b := en.b
		if !b.laidOut || b.fixed {
			// A fixed box overflows the viewport, not the document: it
			// widens nothing (CSS Overflow 3, 2.2: its containing block
			// is the viewport's).
			continue
		}
		m, flat, rigid := en.m, en.flat, en.rigid
		if b.abs {
			flat, rigid = nil, false
			ax, ay := ancestorOffset(b)
			m = typeset.Matrix{A: 1, D: 1, E: ax, F: ay}
			if t, turned := frameTurn(b); turned {
				// A box of an orthogonal flow counts where the flow's turn
				// puts it on the page.
				m = mul(m, t)
			}
		}
		ox, oy := offset(b)
		m = mul(m, typeset.Matrix{A: 1, D: 1, E: ox, F: oy})
		w, h := b.borderW(), b.borderH()
		if t, ok, _ := transformOf(b, typeset.Rect{X: b.x, Y: b.y, Width: w, Height: h}); ok {
			m = mul(m, t)
		}
		rigid = rigid || fixedWidth(b)
		if b.kind == kindBlock || b.kind == kindReplaced {
			if w > 0 && h > 0 {
				count(m, b.x, b.y, b.x+w, b.y+h, rigid)
				fill(flat)
				flat = nil
			} else if !blankAnon(b) {
				flat = &flatBox{up: flat, b: b, m: m, rigid: rigid}
			}
		}
		if b.kind == kindBlock && b.parent != nil && b.st.ClipsX() && b != vp {
			// The box clips its content's sides: its border box alone
			// counts.
			continue
		}
		for _, l := range b.lines {
			for _, it := range l.items {
				count(m, l.x+it.x, l.y, l.x+it.x+it.w, l.y+l.h, false)
				if it.w > 0 {
					fill(flat)
				}
			}
			for _, f := range l.frags {
				count(m, l.x+f.x0, l.y, l.x+f.x1, l.y+l.h, false)
			}
		}
		for _, k := range b.kids {
			stack = append(stack, entry{b: k, m: m, rigid: rigid, flat: flat})
		}
	}
	return right
}

// flatBox is a box without area, where [engine.overflowRight] found it: it
// counts once content in flow in it does.
type flatBox struct {
	// up is the nearest such box around it, nil for none.
	up      *flatBox
	b       *box
	m       typeset.Matrix
	rigid   bool
	counted bool
}

// fixedWidth reports a box whose width is a length, or held to one by its
// min-width: it keeps that width on every page it reaches.
func fixedWidth(b *box) bool {
	if b.st == nil {
		return false
	}
	least := b.st.MinWidth
	return b.st.Width.Kind == css.Points || least.Kind == css.Points && least.Value > 0 && b.w <= least.Value+eps
}

// narrowest answers the least area width of a run of pages: entry i of
// level k is the least of the 2^k pages from i on, so a run is read from two
// entries however many pages it holds. The levels hold the pages resolved
// when the first run is asked for.
type narrowest [][]float64

// of returns the least area width of the pages of g from p to the one a box
// whose bottom is at y ends on, +Inf when p is none of the levels' pages. A
// bottom on a page's cut reaches no further than the page above it.
func (n *narrowest) of(g *geometry, p int, y float64) float64 {
	if *n == nil {
		level := make([]float64, len(g.boxes))
		for i, pb := range g.boxes {
			level[i], _ = areaOf(pb)
		}
		*n = narrowest{level}
		for span := 1; 2*span <= len(g.boxes); span *= 2 {
			up := make([]float64, len(level)-span)
			for i := range up {
				up[i] = min(level[i], level[i+span])
			}
			*n = append(*n, up)
			level = up
		}
	}
	pages := len((*n)[0])
	if p >= pages {
		return math.Inf(1)
	}
	q := max(sort.SearchFloat64s(g.tops[:pages], y-1e-3)-1, p)
	k := bits.Len(uint(q-p+1)) - 1
	return min((*n)[k][p], (*n)[k][q+1-1<<k])
}

// fittedHeight returns the height of the content the first page shows,
// from the top of its page area, for [Options.FitFirstPage], at most the
// area's height and at least one point, or the initial containing block's
// height under [Options.FittedFillsViewport]: the slice of the flow the page
// shows, then its footnote and note areas, which stack under and over that
// slice inside the area (CSS GCPM 3, 3.4). A box that ends on the first page
// counts with its bottom margin, one the cut crosses for its descendants
// and lines that end on the page when part of its content starts on a
// later page, and fills the page otherwise, and so does a fragment that ends there,
// inside the clips of its groups: content a cut carries over takes no room
// on the page. The content of a fixed box paints on every page and takes
// no room of its own.
func (e *engine) fittedHeight(rb *box, d *ditem) float64 {
	areaH := e.areaH(0)
	sliceH, notes := areaH, 0.0
	if e.foot != nil && len(e.foot.pages) > 0 {
		fp := e.foot.pages[0]
		sliceH, notes = e.usableH(0, e.box(0), 0), fp.h+fp.nh
	}
	end := sliceH + eps
	bottom := 0.0
	stack := []*box{rb}
	for len(stack) > 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !b.laidOut || b.fixed || b.kind == kindInline || b.kind == kindText || b.kind == kindBreak || b.y >= end-2*eps {
			continue
		}
		if y := b.y + b.borderH() + max(b.m[css.Bottom], 0); y <= end {
			bottom = max(bottom, y)
			if !clipsContent(b) && b.mc == nil {
				// Content that overflows a box that fits is content the
				// page shows too (CSS Overflow 3, 2.2). The boxes of a
				// multi-column container lie in its columns, at positions
				// of the column flow, which runs on from one column into
				// the next: the container's own box holds them.
				stack = append(stack, b.kids...)
			}
			continue
		}
		if b.mc != nil || !continues(b, end) {
			// The box itself reaches past the cut, or its columns do: it
			// fills the page.
			bottom = sliceH
			continue
		}
		for _, l := range b.lines {
			if y := l.y + l.h; y <= end {
				bottom = max(bottom, y)
			}
		}
		stack = append(stack, b.kids...)
	}
	var walk func(it *ditem, lo, hi float64)
	walk = func(it *ditem, lo, hi float64) {
		for _, k := range it.kids {
			if k.group {
				if k.fixedGroup() {
					continue
				}
				klo, khi := lo, hi
				if fx := k.effects(); fx.clip != nil {
					if y0, y1, ok := pathSpan(fx.clip.Ops); ok {
						klo, khi = max(lo, y0), min(hi, y1)
					}
				}
				if khi > klo {
					walk(k, klo, khi)
				}
				continue
			}
			if k.page > 0 || k.page < 0 && k.y1 > end {
				continue
			}
			bottom = max(bottom, min(k.y1, hi))
		}
	}
	walk(d, math.Inf(-1), math.Inf(1))
	least := 1.0
	if e.opts.FittedFillsViewport {
		least = max(least, e.icbHeight())
	}
	return min(max(clamp(bottom)+notes, least), areaH)
}

// fitFixed lays the fixed boxes of a first page fitted to its content
// ([Options.FitFirstPage]) out again in the page area that page is
// trimmed to, and reports whether it did, the display list d then
// painted before the move. In paged media the containing block of a fixed
// box is the page area (CSS 2.1, 10.1, item 3; CSS Positioned Layout 3,
// 3.1.1: the box repeats on every page, in each page's area), and the
// trimmed page has one, the height of its content; a fixed box takes no
// room on it ([engine.fittedHeight] skips them), so laying them out again
// moves no other box and leaves that height as it is. The flow is not laid
// out again: the fixed boxes alone, and the content positioned inside
// them. The cost is one more paint of the document, its display list built
// again, on a first page that holds a fixed box and whose content is not
// as tall as the initial containing block.
func (e *engine) fitFixed(rb *box, d *ditem) bool {
	if !e.opts.FitFirstPage || e.err != nil {
		return false
	}
	var fixed []*box
	stack := []*box{rb}
	for len(stack) > 0 {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if b.abs && b.fixed && b.laidOut && b.cbBox == nil {
			fixed = append(fixed, b)
			continue
		}
		for i := len(b.kids) - 1; i >= 0; i-- {
			stack = append(stack, b.kids[i])
		}
	}
	if len(fixed) == 0 {
		return false
	}
	h := e.fittedHeight(rb, d)
	if h == e.icbHeight() {
		return false
	}
	e.fixedH = h
	for _, b := range fixed {
		e.layoutPositionedBox(b)
	}
	return e.err == nil
}

// assembledBox returns the page box page k is assembled with: its own,
// the first trimmed to its content under [Options.FitFirstPage], fitH
// being that content's height.
func (e *engine) assembledBox(k int, fitH float64) PageBox {
	pb := e.box(k)
	if k == 0 && e.opts.FitFirstPage {
		pb.Height = pb.Margin[css.Top] + fitH + pb.Margin[css.Bottom]
	}
	return pb
}

// continues reports whether a line or a box inside b starts at or below
// end, on a later page, through boxes the cut crosses: the cut falls
// between pieces of b's content rather than across a box of it.
func continues(b *box, end float64) bool {
	stack := []*box{b}
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, l := range c.lines {
			if l.y >= end-2*eps {
				return true
			}
		}
		for _, k := range c.kids {
			if !k.laidOut || k.kind == kindInline || k.kind == kindText || k.kind == kindBreak || k.fixed {
				continue
			}
			if k.y >= end-2*eps {
				return true
			}
			if k.y+k.borderH() > end {
				stack = append(stack, k)
			}
		}
	}
	return false
}

// clipsContent reports whether the block b clips what overflows its
// bottom: an overflow-y other than visible that does not pass to the
// viewport (CSS Overflow 3, 3.1).
func clipsContent(b *box) bool {
	return b.kind == kindBlock && b.st.ClipsY() && !b.toViewport()
}
