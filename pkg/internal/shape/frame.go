package shape

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// FrameEdge is one edge of a frame: a rectangle and the radii of its
// elliptical corners, horizontal then vertical, clockwise from the top
// left, both 0 for a sharp corner.
type FrameEdge struct {
	Rect  typeset.Rect
	Radii [4][2]float64
}

// Frame returns the path of the sides in on, top, right, bottom and left,
// of the frame between the edges outer and inner: one closed subpath for
// each run of sides that meet, so that no seam shows between them and no
// edge is drawn where the frame has no width. The subpaths don't overlap,
// and either fill rule fills them. It returns nil when on holds no side or
// all four, whose frame is the two edges filled even-odd.
//
// widths are the widths of the whole frame's sides. A run that ends at a
// corner is cut there along the diagonal the widths of the two sides set
// (CSS Backgrounds 3, 4.4), and takes the whole corner when the corner's
// other side has no width.
func Frame(outer, inner FrameEdge, widths [4]float64, on [4]bool) []typeset.PathOp {
	first := -1
	for s := range 4 {
		if on[s] && !on[(s+3)%4] {
			first = s
			break
		}
	}
	if first < 0 {
		return nil
	}
	var b frameBuilder
	for i := 0; i < 4; {
		s := (first + i) % 4
		if !on[s] {
			i++
			continue
		}
		n := 1
		for i+n < 4 && on[(s+n)%4] {
			n++
		}
		b.run(outer, inner, widths, s, n)
		i += n
	}
	return b.ops
}

// frameBuilder builds the subpaths of [Frame]; last is the current point.
type frameBuilder struct {
	ops  []typeset.PathOp
	last typeset.Point
}

// run appends the subpath of the n sides from side s on: clockwise along
// the outer edge, then back along the inner one. Corner c lies between
// side c-1 and side c.
func (b *frameBuilder) run(outer, inner FrameEdge, widths [4]float64, s, n int) {
	for i := range n + 1 {
		c := (s + i) % 4
		a := outer.corner(c).cut(widths, c, i == 0, i == n)
		if i == 0 {
			b.ops = append(b.ops, typeset.PathOp{Kind: typeset.MoveTo, P: [3]typeset.Point{a.p[0]}})
			b.last = a.p[0]
		}
		b.arc(a)
	}
	for i := n; i >= 0; i-- {
		c := (s + i) % 4
		a := inner.corner(c).cut(widths, c, i == 0, i == n)
		a.p[0], a.p[1], a.p[2], a.p[3] = a.p[3], a.p[2], a.p[1], a.p[0]
		b.arc(a)
	}
	b.ops = append(b.ops, typeset.PathOp{Kind: typeset.ClosePath})
}

// frameTouch is the distance in points under which two points of a frame
// are one: far under the hundredth of a point a page is written to, and
// over the rounding of a page's coordinates.
const frameTouch = 1e-6

// arc appends a line to the start of a, unless the path is there, and a.
func (b *frameBuilder) arc(a frameCorner) {
	if d := a.p[0]; math.Abs(d.X-b.last.X) > frameTouch || math.Abs(d.Y-b.last.Y) > frameTouch {
		b.ops = append(b.ops, typeset.PathOp{Kind: typeset.LineTo, P: [3]typeset.Point{d}})
	}
	if !a.sharp() {
		b.ops = append(b.ops, typeset.PathOp{Kind: typeset.CurveTo, P: [3]typeset.Point{a.p[1], a.p[2], a.p[3]}})
	}
	b.last = a.p[3]
}

// frameCorner is a corner of an edge, clockwise: the cubic Bézier of its
// quarter ellipse, four times the corner itself when it is sharp. before
// and after are the lengths of its radii along the side before the corner
// and along the one after it.
type frameCorner struct {
	p             [4]typeset.Point
	before, after float64
}

// sharp reports a corner without a curve.
func (a frameCorner) sharp() bool { return a.p[0] == a.p[3] }

// corner returns corner c of e, clockwise from the top left.
func (e FrameEdge) corner(c int) frameCorner {
	r := e.Rect
	at := typeset.Point{X: r.X, Y: r.Y}
	if c == 1 || c == 2 {
		at.X = r.X + r.Width
	}
	if c >= 2 {
		at.Y = r.Y + r.Height
	}
	rx, ry := e.Radii[c][0], e.Radii[c][1]
	if !(rx > 0) || !(ry > 0) {
		return frameCorner{p: [4]typeset.Point{at, at, at, at}}
	}
	// dx and dy point from the corner into the edge.
	dx, dy := rx, ry
	if c == 1 || c == 2 {
		dx = -rx
	}
	if c >= 2 {
		dy = -ry
	}
	const k = 1 - typeset.Kappa
	onX := func(f float64) typeset.Point { return typeset.Point{X: at.X + float64(dx*f), Y: at.Y} }
	onY := func(f float64) typeset.Point { return typeset.Point{X: at.X, Y: at.Y + float64(dy*f)} }
	if c == 0 || c == 2 {
		// The side before is the left or the right one.
		return frameCorner{p: [4]typeset.Point{onY(1), onY(k), onX(k), onX(1)}, before: ry, after: rx}
	}
	return frameCorner{p: [4]typeset.Point{onX(1), onX(k), onY(k), onY(1)}, before: rx, after: ry}
}

// cut returns the part of corner c after the diagonal the widths of its
// two sides set, when a run starts there, or before it, when a run ends
// there.
func (a frameCorner) cut(widths [4]float64, c int, start, end bool) frameCorner {
	if a.sharp() || !start && !end {
		return a
	}
	// The diagonal leaves the corner by the width of the side before along
	// the side after, and by the width of the side after along the side
	// before.
	const k = 1 - typeset.Kappa
	wb, wa := max(widths[(c+3)%4], 0), max(widths[c], 0)
	reach := func(t float64) float64 {
		u := 1 - t
		square := float64(t * t)
		return float64(3*u*square*k) + float64(square*t)
	}
	if start && wb <= 0 || end && wa <= 0 {
		return a
	}
	lo, hi := 0.0, 1.0
	for range 40 {
		mid := float64((lo + hi) / 2)
		if float64(a.after*reach(mid)*wa) < float64(a.before*reach(1-mid)*wb) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return a.split((lo+hi)/2, start)
}

// split returns the part of the curve of a after t, or before it, by de
// Casteljau's construction.
func (a frameCorner) split(t float64, after bool) frameCorner {
	mix := func(p, q typeset.Point) typeset.Point {
		return typeset.Point{X: p.X + float64((q.X-p.X)*t), Y: p.Y + float64((q.Y-p.Y)*t)}
	}
	p01, p12, p23 := mix(a.p[0], a.p[1]), mix(a.p[1], a.p[2]), mix(a.p[2], a.p[3])
	p012, p123 := mix(p01, p12), mix(p12, p23)
	at := mix(p012, p123)
	if after {
		a.p = [4]typeset.Point{at, p123, p23, a.p[3]}
	} else {
		a.p = [4]typeset.Point{a.p[0], p01, p012, at}
	}
	return a
}
