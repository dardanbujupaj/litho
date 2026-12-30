package stroke

import (
	"context"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// runPoints is how many points of a line [Stream.Read] strokes as one contour. A
// longer line is stroked in parts that share a segment, so each corner is joined
// in one part or the other, and their union is the stroke of the line.
const runPoints = 64

// viewMargin is how far, in device pixels, past the view a stroke is still
// drawn, so where a line is left off shows nowhere: a caller may move the
// outline by a pixel ([Stream.Read]).
const viewMargin = 2

// togglesPerPixel is how often a dash pattern may pass from one element to the
// next in a pixel along a line and still be laid dash by dash.
const togglesPerPixel = 4

// segmentsPerContextCheck is how many segments are stroked between two looks at
// the context.
const segmentsPerContextCheck = 1 << 12

// Stream strokes a path without holding its outline: [Stream.Read] makes the
// part of it a view shows, each time it is asked. It serves a path whose outline
// has too many points for [OutlineWithin].
//
// A Stream is immutable and safe for concurrent use.
type Stream struct {
	path geom.Path
	pen  pen
	inv  geom.Matrix
	// raster is the whole of what views show.
	raster geom.Rect
	// reach is how far, in device pixels, the stroke lies from its line.
	reach float64
	dash  dashIndex
	// from holds, for a dashed stroke, how far into its pattern each line and
	// curve of the path starts, by its place among them.
	from []float64
}

// NewStream returns the stroke of path with s under ctm, as [Outline] takes and
// checks them, for a raster of the device pixels raster. The Stream keeps path
// and reads it at each [Stream.Read]: don't modify it while the Stream is in
// use.
func NewStream(ctx context.Context, path geom.Path, s Style, ctm geom.Matrix, tolerance float64, raster geom.Rect) (*Stream, error) {
	pn, err := newPen(path, s, ctm, tolerance)
	if err != nil {
		return nil, err
	}
	st := &Stream{path: path, pen: pn, raster: raster.Grow(viewMargin)}
	var ok bool
	if st.inv, ok = ctm.Invert(); !ok {
		// The outline of a stroke mapped onto a line encloses nothing.
		st.path = geom.Path{}
		return st, nil
	}
	half := pn.style.Width / 2 * pn.stretch
	if pn.hairline() {
		half = hairlineWidth / 2
	}
	st.reach = half * math.Sqrt2
	if pn.style.Join == MiterJoin {
		st.reach = half * max(math.Sqrt2, pn.style.MiterLimit)
	}
	if !pn.dashed {
		return st, nil
	}
	fill := 0.0
	if pn.style.Cap != ButtCap {
		fill = pn.style.Width
	}
	st.dash = newDashIndex(pn.pattern, fill)
	m := measure{Stream: st, ctx: ctx, phase: pn.pattern.phase}
	if err := walk(path, &m); err != nil {
		return nil, fmt.Errorf("measuring the stroked path: %w", err)
	}
	st.from = m.from
	return st, nil
}

// Bounds returns a rectangle that holds the stroke, in device space. It reports
// false for a path of no point and under a ctm that cannot be inverted.
func (st *Stream) Bounds() (geom.Rect, bool) {
	r, ok := st.path.Transform(st.pen.ctm).Bounds()
	return r.Grow(st.reach), ok
}

// Steps is how many steps the stroked path holds.
func (st *Stream) Steps() int { return len(st.path.Ops) }

// Read gives emit closed contours whose union, under the nonzero winding rule, is
// what the stroke covers of view, a part of the raster: each a polyline in
// device space that ends where it starts. What lies more than a pixel outside
// view may be left out. emit does not keep the points.
//
// Dashes too short to tell apart in a pixel are drawn as one dash of their
// length in all in each, so a line costs its pixels, whatever its pattern.
//
// Read fails with the error of ctx once it is done, and with [ErrMalformedPath]
// for a path whose steps consume more points than it holds.
func (st *Stream) Read(ctx context.Context, view geom.Rect, emit func([]geom.Point)) error {
	d := &drawing{Stream: st, ctx: ctx, view: view.Grow(viewMargin), emit: emit, stroker: st.pen.stroker(math.MaxInt)}
	d.near = d.view.Grow(st.reach)
	if st.pen.dashed {
		d.dasher = dasher{dp: st.pen.pattern, to: drawnDash{d}}
		d.corners = rectCorners(d.view, st.inv)
	}
	if err := walk(st.path, d); err != nil {
		return fmt.Errorf("stroking a path: %w", err)
	}
	return nil
}

// measure is the [steps] that finds where in its dash pattern each segment
// starts.
type measure struct {
	*Stream
	ctx   context.Context // one NewStream's context, never kept past it
	phase float64
	from  []float64

	first, at geom.Point
	u         float64
}

func (m *measure) begin(at geom.Point) { m.first, m.at, m.u = at, at, m.phase }

func (m *measure) line(to geom.Point) {
	m.from = append(m.from, m.u)
	m.add(to, false)
}

func (m *measure) curve(c1, c2, to geom.Point) {
	m.from = append(m.from, m.u)
	m.parts([4]geom.Point{m.at, c1, c2, to}, m.raster.Grow(m.reach), func(c [4]geom.Point, n int, _ bool) {
		cubicPoints(c[0], c[1], c[2], c[3], n, m.add)
	})
}

func (m *measure) add(p geom.Point, _ bool) {
	m.u += detmath.Hypot(p.X-m.at.X, p.Y-m.at.Y)
	m.at = p
}

func (m *measure) end(closed bool) {
	if closed {
		m.line(m.first)
	}
}

func (m *measure) stop() error {
	if len(m.from)%segmentsPerContextCheck == 0 {
		return m.ctx.Err()
	}
	return nil
}

// drawing is the [steps] of one [Stream.Read].
type drawing struct {
	*Stream
	ctx context.Context // one Read's context, never kept past it
	// view is what is drawn, near where a line may lie and reach it.
	view, near geom.Rect
	corners    [4]geom.Point // of view, in user space, for a dashed stroke
	emit       func([]geom.Point)
	contour    []geom.Point
	stroker
	segments int

	// The subpath: its first point, the next one apart from it, the last one,
	// and whether it holds a segment.
	first, second, at geom.Point
	hasSecond, drawn  bool
	// run is the part of the line not stroked yet. start is the cap it starts
	// with, and whole says it starts where the subpath does.
	run   piece
	start Cap
	whole bool

	dasher dasher
	u      float64 // how far into the pattern the point at lies
	laid   bool    // dasher is at u
}

func (d *drawing) begin(at geom.Point) {
	d.first, d.second, d.at, d.hasSecond, d.drawn = at, at, at, false, false
	if d.pen.dashed {
		d.run, d.u = piece{}, d.pen.pattern.phase
		d.dasher.start(at)
		d.laid = true
		return
	}
	// Whether the line has a cap here shows when the subpath ends.
	d.open(at, ButtCap)
	d.whole = true
}

// open starts a run at p.
func (d *drawing) open(p geom.Point, start Cap) {
	d.run.pts, d.run.smooth = append(d.run.pts[:0], p), append(d.run.smooth[:0], false)
	d.start, d.whole = start, false
}

func (d *drawing) line(to geom.Point) {
	d.drawn = true
	if d.enter(to, d.at, to) {
		d.segment(to, false)
	}
}

func (d *drawing) curve(c1, c2, to geom.Point) {
	d.drawn = true
	if !d.enter(to, d.at, c1, c2, to) {
		return
	}
	near := d.near
	if d.pen.dashed {
		// The same parts for every view, so the dashes lie at the same places.
		near = d.raster.Grow(d.reach)
	}
	d.parts([4]geom.Point{d.at, c1, c2, to}, near, func(c [4]geom.Point, n int, shown bool) {
		if !shown {
			if d.pen.dashed {
				at := c[0]
				cubicPoints(c[0], c[1], c[2], c[3], n, func(p geom.Point, _ bool) {
					d.u += detmath.Hypot(p.X-at.X, p.Y-at.Y)
					at = p
				})
			}
			d.skip(c[3])
			return
		}
		cubicPoints(c[0], c[1], c[2], c[3], n, func(p geom.Point, smooth bool) {
			// Where two parts of a curve meet, the curve goes on.
			d.segment(p, smooth || c[3] != to)
		})
	})
}

// parts cuts the curve c in parts of [runPoints] chords or fewer, and gives each
// to part with how many chords draw it and whether it may lie in near, in device
// space. A part that does not is cut no further, however long: its chords serve
// to measure it. So a curve costs what near shows of it, not its length.
func (st *Stream) parts(c [4]geom.Point, near geom.Rect, part func(c [4]geom.Point, n int, shown bool)) {
	geom.HalveCurve(c, geom.MaxCurveHalvings, func(c [4]geom.Point, last bool) bool {
		n := cubicSteps(c[0], c[1], c[2], c[3], st.pen.userTol)
		if st.outside(near, c[:]...) {
			part(c, min(n, runPoints), false)
			return true
		}
		if n > runPoints && !last {
			return false
		}
		part(c, n, true)
		return true
	})
}

// enter counts the line or curve to to, whose control points are hull, and
// reports whether it may show. One that does not is passed over.
func (d *drawing) enter(to geom.Point, hull ...geom.Point) bool {
	if d.pen.dashed {
		d.u = d.from[d.segments]
	}
	d.segments++
	if !d.hidden(hull...) {
		return true
	}
	d.skip(to)
	return false
}

// hidden reports whether a line with the control points hull shows nowhere in
// the view.
func (d *drawing) hidden(hull ...geom.Point) bool { return d.outside(d.near, hull...) }

// outside reports whether a line with the user-space control points hull lies
// outside near, in device space.
func (st *Stream) outside(near geom.Rect, hull ...geom.Point) bool {
	var in [4]geom.Point
	for i, p := range hull {
		in[i] = st.pen.ctm.Apply(p)
	}
	return near.Outside(in[:len(hull)]...)
}

// skip goes on from to, what leads there left out.
func (d *drawing) skip(to geom.Point) {
	d.note(to)
	d.flush(ButtCap)
	d.at, d.laid = to, false
	if d.pen.dashed {
		d.run.pts = d.run.pts[:0]
		return
	}
	d.open(to, ButtCap)
}

// note keeps p when it is the first point apart from the start of the subpath.
func (d *drawing) note(p geom.Point) {
	if !d.hasSecond && p != d.first {
		d.second, d.hasSecond = p, true
	}
}

// segment goes on to p.
func (d *drawing) segment(p geom.Point, smooth bool) {
	d.note(p)
	if d.pen.dashed {
		if p != d.at {
			d.lay(d.at, p, smooth)
		}
	} else {
		d.extend(p, smooth)
	}
	d.at = p
}

// extend adds p to the run, and strokes the run when it is long.
func (d *drawing) extend(p geom.Point, smooth bool) {
	r := &d.run
	if n := len(r.pts); r.pts[n-1] == p {
		r.smooth[n-1] = r.smooth[n-1] && smooth
		return
	}
	r.add(p, smooth)
	if n := len(r.pts); n > runPoints {
		d.stroke(d.start, ButtCap)
		r.pts = append(r.pts[:0], r.pts[n-2:]...)
		r.smooth = append(r.smooth[:0], r.smooth[n-2:]...)
		d.start, d.whole = ButtCap, false
	}
}

// flush strokes the run, and ends it with a cap.
func (d *drawing) flush(end Cap) {
	if len(d.run.pts) > 1 {
		d.stroke(d.start, end)
	}
}

// stroke strokes the points of the run as an open line.
func (d *drawing) stroke(start, end Cap) {
	if len(d.run.pts) == 2 && start == ButtCap && end == ButtCap {
		d.bar(d.run.pts[0], d.run.pts[1])
		return
	}
	pc := d.pen.place(d.run)
	switch {
	case len(pc.pts) > 1:
		d.stroker.open(pc, start, end)
	case start != ButtCap && end != ButtCap:
		// A line shorter than the device tells apart paints its caps.
		d.piece(pc)
	}
	d.give()
}

// bar draws the line from a to b, without caps, as [stroker.open] does.
func (d *drawing) bar(a, b geom.Point) {
	if d.pen.hairline() {
		a, b = d.pen.ctm.Apply(a), d.pen.ctm.Apply(b)
	}
	if a == b {
		return
	}
	n := scale(left(unit(sub(b, a))), d.half)
	d.contour = append(d.contour[:0], finitePoint(d.m.Apply(add(a, n))), finitePoint(d.m.Apply(add(b, n))),
		finitePoint(d.m.Apply(sub(b, n))), finitePoint(d.m.Apply(sub(a, n))))
	d.emit(append(d.contour, d.contour[0]))
}

// finitePoint returns p with a coordinate that overflows, far outside any view,
// put at the largest there is.
func finitePoint(p geom.Point) geom.Point {
	return geom.Point{
		X: min(max(p.X, -math.MaxFloat64), math.MaxFloat64),
		Y: min(max(p.Y, -math.MaxFloat64), math.MaxFloat64),
	}
}

// give hands the contours stroked so far to emit.
func (d *drawing) give() {
	out := &d.out
	k := 0
	for _, op := range out.Ops {
		if op == geom.Close {
			d.emit(append(d.contour, d.contour[0]))
			continue
		}
		p := out.Pts[k]
		if k++; op == geom.MoveTo {
			d.contour = d.contour[:0]
		}
		d.contour = append(d.contour, finitePoint(p))
	}
	out.Ops, out.Pts = out.Ops[:0], out.Pts[:0]
}

func (d *drawing) end(closed bool) {
	switch {
	case !closed && !d.drawn:
		return
	case !d.hasSecond:
		d.point(closed)
		return
	}
	if d.pen.dashed {
		if closed {
			if d.enter(d.first, d.at, d.first) {
				d.segment(d.first, false)
			}
		}
		if d.laid {
			d.dasher.end()
		}
		d.run.pts = d.run.pts[:0]
		return
	}
	if d.whole {
		pc := d.run
		pc.closed = closed
		d.piece(d.pen.place(pc.dedupe()))
		d.give()
		return
	}
	if closed {
		if !d.hidden(d.at, d.first) {
			d.extend(d.first, false)
		} else {
			d.skip(d.first)
		}
		// The corner at the start.
		d.extend(d.second, false)
		d.flush(ButtCap)
		return
	}
	d.flush(d.cap)
	d.run.pts = append(d.run.pts[:0], d.first, d.second)
	d.run.smooth = append(d.run.smooth[:0], false, false)
	d.stroke(d.cap, ButtCap)
}

// point strokes a subpath of a single point.
func (d *drawing) point(closed bool) {
	if d.pen.dashed {
		if closed {
			// The segment that closes the subpath.
			d.segments++
		}
		if !d.dasher.on {
			return
		}
	}
	d.piece(d.pen.place(piece{pts: []geom.Point{d.first}, smooth: []bool{false}, closed: closed, degenerate: true}))
	d.give()
}

// stop looks at the context now and then.
func (d *drawing) stop() error {
	if d.segments%segmentsPerContextCheck == 0 {
		return d.ctx.Err()
	}
	return nil
}

// drawnDash is the [dashes] of a drawing.
type drawnDash struct{ *drawing }

func (d drawnDash) begin(at geom.Point, capped bool) { d.open(at, d.capIf(capped)) }

func (d drawnDash) add(p geom.Point, smooth bool) { d.extend(p, smooth) }

func (d drawnDash) end(along geom.Point, zero, capped bool) {
	if len(d.run.pts) == 1 && zero {
		pc := piece{pts: d.run.pts, smooth: d.run.smooth, tangent: along}
		d.piece(d.pen.place(pc))
		d.give()
	} else {
		d.flush(d.capIf(capped))
	}
	d.run.pts = d.run.pts[:0]
}

// capIf returns the cap of the style, none unless capped.
func (d *drawing) capIf(capped bool) Cap {
	if capped {
		return d.cap
	}
	return ButtCap
}

// lay lays the dash pattern along the segment from a to b, apart from each
// other, and leaves out the dashes that show nowhere in the view. A point the
// stroke covers lies abreast of a dash, or within reach of the cap of the nearest
// one on either side, so past what is abreast of the view one dash each way is
// drawn.
func (d *drawing) lay(a, b geom.Point, smooth bool) {
	l := detmath.Hypot(b.X-a.X, b.Y-a.Y)
	g := segment{a: a, b: b, l: l, along: geom.Point{X: (b.X - a.X) / l, Y: (b.Y - a.Y) / l}, u: d.u}
	d.u += l
	t0, t1, ok := d.abreast(g, d.near, d.corners)
	x, to := &d.dash, drawnDash{d}
	lost := ok && x.lost(g.u+t1)
	if !d.laid || t0 > 0 || !ok || lost {
		d.flush(ButtCap)
		d.run.pts = d.run.pts[:0]
		if d.laid = false; !ok {
			return
		}
		if lost {
			// Where its dashes lie cannot be told: the line shows solid.
			d.bar(a, b)
			return
		}
		d.dasher.enter(x.at(g.u + t0))
		if d.dasher.on {
			to.begin(g.point(t0), false)
		} else if end := t0 - (x.lengths[d.dasher.idx] - d.dasher.rem); end >= 0 {
			before := x.lengths[d.dasher.idx-1]
			d.dashAt(g, max(end-before, 0), end, before <= end, true)
		}
	}
	pixels := float64((t1 - t0) * g.pixels(d.pen.ctm))
	if x.passed(g.u+t1)-x.passed(g.u+t0) > togglesPerPixel*(pixels+1) {
		d.flush(ButtCap)
		d.blend(g, t0, t1)
		d.dasher.along = g.along
		if d.dasher.enter(x.at(g.u + t1)); d.dasher.on {
			to.begin(g.point(t1), false)
		} else {
			d.run.pts = d.run.pts[:0]
		}
	} else {
		d.dasher.segment(a, b, l, t0, t1, smooth, math.MaxInt)
	}
	if d.laid = t1 >= l; d.laid {
		return
	}
	// The dash the view ends in, or the next one.
	end := t1 + d.dasher.rem
	if d.dasher.on {
		to.add(g.point(end), false)
		to.end(g.along, d.dasher.zero, end <= l)
	} else if end <= l {
		next := x.lengths[(d.dasher.idx+1)%len(x.lengths)]
		d.dashAt(g, end, min(end+next, l), true, end+next <= l)
	}
}

// dashAt draws the dash from t0 to t1 of g.
func (d *drawing) dashAt(g segment, t0, t1 float64, start, end bool) {
	to := drawnDash{d}
	to.begin(g.point(t0), start)
	to.add(g.point(t1), false)
	to.end(g.along, t0 == t1, end)
}

// blend draws the part of g from t0 to t1, whose dashes are too many for its
// pixels: in each pixel along it one dash as long as those in it together, their
// caps counted. The pixels are counted from the start of g, so every view draws
// the same dashes.
func (d *drawing) blend(g segment, t0, t1 float64) {
	step := 1 / g.pixels(d.pen.ctm)
	// A skewed matrix can put a stretch of the line that no view shows abreast of
	// the raster: no more dashes than twice the pixels along two sides of it.
	r := d.raster
	if a, b, ok := d.abreast(g, r.Grow(d.reach), rectCorners(r, d.inv)); ok {
		step = max(step, (b-a)/(2*(r.Max.X-r.Min.X+r.Max.Y-r.Min.Y)))
	}
	first := math.Floor(t0 / step)
	from, end := 0.0, 0.0 // the dash not drawn yet
	inked := d.dash.ink(g.u + max(first*step, 0))
	draw := func() {
		if end > from {
			d.bar(g.point(from), g.point(end))
		}
	}
	for i := range int(math.Ceil(t1/step) - first) { // fits int: at most twice the sides of the raster
		s0 := max((first+float64(i))*step, 0)
		s1 := min((first+float64(i)+1)*step, g.l)
		past := d.dash.ink(g.u + s1)
		ink := past - inked
		inked = past
		if ink <= 0 {
			continue
		}
		if s0 > end || end == 0 {
			draw()
			from = s0
		}
		// A pixel painted whole goes on into the next.
		if end = min(s0+ink, s1); ink >= (s1-s0)*(1-1e-9) {
			end = s1
		}
	}
	draw()
}

// segment is a straight piece of a dashed line, in user space: from a to b, of
// length l along the unit vector along, its start at u in the pattern.
type segment struct {
	a, b, along geom.Point
	l, u        float64
}

func (g *segment) point(t float64) geom.Point { return pointAt(g.a, g.b, g.along, g.l, t) }

// pixels returns how many device pixels a unit of the line is long.
func (g *segment) pixels(ctm geom.Matrix) float64 {
	v := ctm.ApplyVector(g.along)
	return detmath.Hypot(v.X, v.Y)
}

// abreast returns the lengths t0 to t1 of g that lie abreast of the rectangle of
// the user-space corners corners, and in near, the device space around it a line
// must reach for its stroke to show. They are one length, the nearest, when g
// lies wholly to one side. It reports false when g is not in near.
func (d *drawing) abreast(g segment, near geom.Rect, corners [4]geom.Point) (t0, t1 float64, ok bool) {
	a, b := d.pen.ctm.Apply(g.a), d.pen.ctm.Apply(g.b)
	t0, t1 = 0, 1
	for _, side := range [4][2]float64{
		{a.X - near.Min.X, b.X - near.Min.X},
		{near.Max.X - a.X, near.Max.X - b.X},
		{a.Y - near.Min.Y, b.Y - near.Min.Y},
		{near.Max.Y - a.Y, near.Max.Y - b.Y},
	} {
		// How far each end lies inside the side.
		switch in, out := side[0], side[1]; {
		case in < 0 && out < 0:
			return 0, 0, false
		case in < 0:
			t0 = max(t0, in/(in-out))
		case out < 0:
			t1 = min(t1, in/(in-out))
		}
	}
	if t0 > t1 {
		return 0, 0, false
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, c := range corners {
		t := float64((c.X-g.a.X)*g.along.X) + float64((c.Y-g.a.Y)*g.along.Y)
		lo, hi = min(lo, t), max(hi, t)
	}
	t0 = min(max(t0*g.l, lo), g.l)
	t1 = max(min(t1*g.l, hi), t0)
	return t0, t1, true
}

// rectCorners returns the corners of r through m.
func rectCorners(r geom.Rect, m geom.Matrix) [4]geom.Point {
	return [4]geom.Point{
		m.Apply(r.Min), m.Apply(geom.Point{X: r.Max.X, Y: r.Min.Y}),
		m.Apply(r.Max), m.Apply(geom.Point{X: r.Min.X, Y: r.Max.Y}),
	}
}
