package stroke

import (
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// maxCurveSegments caps the line segments one cubic flattens into. Anti-DoS
// guard, not spec-mandated: a curve with control points far apart would
// otherwise ask for an unbounded count. 4096 segments hold a curve spanning
// a 15000-pixel page within a tenth of a pixel, past any real page size.
const maxCurveSegments = 4096

// piece is a polyline to stroke: a flattened subpath or one dash of it.
type piece struct {
	pts []geom.Point
	// smooth[i] reports that pts[i] lies inside a flattened curve, where the
	// stroke joins round whatever the join style.
	smooth []bool
	closed bool
	// tangent orients the cap of a piece that is a single point; the zero
	// vector stands for the x axis.
	tangent geom.Point
	// degenerate marks a whole subpath that is a single point, as opposed to
	// a zero-length dash: ISO 32000-1, 8.5.3.2 paints the former with round
	// caps only.
	degenerate bool
}

func (pc *piece) add(p geom.Point, smooth bool) {
	pc.pts = append(pc.pts, p)
	pc.smooth = append(pc.smooth, smooth)
}

// startPiece returns the piece of the point at, with room for the second one a
// line or a dash goes on to.
func startPiece(at geom.Point) piece {
	pc := piece{pts: make([]geom.Point, 0, 2)}
	pc.add(at, false)
	return pc
}

// dedupe drops each point equal to its predecessor, and for a closed piece
// the last point when it equals the first. A merged point is smooth only when
// both points were, since a corner that falls on a curve point stays a
// corner. A piece with no point equal to its predecessor keeps its arrays.
func (pc piece) dedupe() piece {
	out := pc
	i := 1
	for i < len(pc.pts) && pc.pts[i] != pc.pts[i-1] {
		i++
	}
	// Most pieces repeat no point, and are not copied.
	if i < len(pc.pts) {
		out.pts, out.smooth = nil, nil
		for i, p := range pc.pts {
			if n := len(out.pts); n > 0 && out.pts[n-1] == p {
				out.smooth[n-1] = out.smooth[n-1] && pc.smooth[i]
				continue
			}
			out.add(p, pc.smooth[i])
		}
	}
	if out.closed && len(out.pts) > 1 && out.pts[len(out.pts)-1] == out.pts[0] {
		out.pts = out.pts[:len(out.pts)-1]
		out.smooth = out.smooth[:len(out.smooth)-1]
	}
	return out
}

// transform maps the piece through m and dedupes it again, since a singular
// or shrinking m can merge points.
func (pc piece) transform(m geom.Matrix) piece {
	t := pc.tangent
	if t == (geom.Point{}) {
		t = geom.Point{X: 1}
	}
	out := piece{
		pts:        make([]geom.Point, len(pc.pts)),
		smooth:     append([]bool(nil), pc.smooth...),
		closed:     pc.closed,
		tangent:    m.ApplyVector(t),
		degenerate: pc.degenerate,
	}
	for i, p := range pc.pts {
		out.pts[i] = m.Apply(p)
	}
	return out.dedupe()
}

// steps takes the steps of a path, with those ISO 32000-1, 8.5.2.1 implies made
// plain: every line and curve starts at the point the last step ended on.
type steps interface {
	// begin starts a subpath, after end when one is open.
	begin(at geom.Point)
	line(to geom.Point)
	curve(c1, c2, to geom.Point)
	// end ends the subpath, closed by h or left open.
	end(closed bool)
	// stop reports an error that ends the walk.
	stop() error
}

// walk gives to the steps of p.
func walk(p geom.Path, to steps) error {
	var (
		start      geom.Point
		hasCurrent bool
		started    bool // a subpath is open
		k          int
	)
	for _, op := range p.Ops {
		need := 0
		switch op {
		case geom.MoveTo, geom.LineTo:
			need = 1
		case geom.CubicTo:
			need = 3
		case geom.Close:
		}
		if k+need > len(p.Pts) {
			return fmt.Errorf("path step %d wants %d points, %d left: %w", op, need, len(p.Pts)-k, ErrMalformedPath)
		}
		switch op {
		case geom.MoveTo:
			if started {
				to.end(false)
			}
			start = p.Pts[k]
			to.begin(start)
			started, hasCurrent = true, true
		case geom.LineTo, geom.CubicTo:
			if !hasCurrent {
				// An l or c with no current point is an error in the content
				// stream: ISO 32000-1, 8.5.2.1 begins every path with m or re.
				// As a lenient reader, litho ignores the segment rather than
				// rejecting the whole path.
				break
			}
			if !started {
				// Per ISO 32000-1, 8.5.2.1, h leaves the current point at the
				// start of the closed subpath, and a following l or c opens a
				// new one there.
				to.begin(start)
				started = true
			}
			if op == geom.LineTo {
				to.line(p.Pts[k])
			} else {
				to.curve(p.Pts[k], p.Pts[k+1], p.Pts[k+2])
			}
		case geom.Close:
			if started {
				to.end(true)
				started = false
			}
		}
		if err := to.stop(); err != nil {
			return err
		}
		k += need
	}
	if started {
		to.end(false)
	}
	return to.stop()
}

// pieces is the [steps] of [flatten].
type pieces struct {
	tol   float64
	most  int // the segments the flattened path may hold
	out   []piece
	cur   piece
	drawn bool // cur holds a segment
	total int
}

func (f *pieces) begin(at geom.Point) {
	f.cur, f.drawn = startPiece(at), false
}

func (f *pieces) line(to geom.Point) {
	f.cur.add(to, false)
	f.drawn = true
	f.total++
}

func (f *pieces) curve(c1, c2, to geom.Point) {
	f.drawn = true
	p0 := f.cur.pts[len(f.cur.pts)-1]
	n := cubicSteps(p0, c1, c2, to, f.tol)
	if f.total += n; f.stop() == nil {
		cubicPoints(p0, c1, c2, to, n, f.cur.add)
	}
}

func (f *pieces) end(closed bool) {
	if closed || f.drawn {
		f.cur.closed = closed
		pc := f.cur.dedupe()
		pc.degenerate = len(pc.pts) == 1
		f.out = append(f.out, pc)
	}
}

// stop bounds the flattened segments by the points the outline may hold, which
// bounds the memory of the flattening. They are counted before coincident points
// merge and dashes are cut.
func (f *pieces) stop() error {
	if f.total > f.most {
		return fmt.Errorf("more than %d points: %w", f.most, ErrTooComplex)
	}
	return nil
}

// flatten splits p into subpaths and flattens their curves to line segments
// within tol, into no more than most segments. Lone MoveTo steps produce no piece
// (ISO 32000-1, 8.5.3.2 paints a degenerate subpath only when it is closed or
// holds two or more coincident points).
func flatten(p geom.Path, tol float64, most int) ([]piece, error) {
	f := pieces{tol: tol, most: most}
	if err := walk(p, &f); err != nil {
		return nil, err
	}
	return f.out, nil
}

// cubicSteps returns the number of equal parameter steps that keep the chords
// of the cubic within tol of it, [maxCurveSegments] at the most. By Wang's
// bound, a degree-3 Bézier split into n uniform steps deviates from its chords
// by at most 3/4·M/n², M being the larger norm of the second differences of the
// control points.
func cubicSteps(p0, p1, p2, p3 geom.Point, tol float64) int {
	m := max(
		detmath.Hypot(p0.X-2*p1.X+p2.X, p0.Y-2*p1.Y+p2.Y),
		detmath.Hypot(p1.X-2*p2.X+p3.X, p1.Y-2*p2.Y+p3.Y),
	)
	f := math.Ceil(math.Sqrt(0.75 * m / tol))
	if f >= maxCurveSegments || math.IsNaN(f) {
		return maxCurveSegments
	}
	return max(int(f), 1)
}

// cubicPoints gives add n points of the cubic from p0 to end, p0 left out, the
// interior ones marked smooth.
func cubicPoints(p0, c1, c2, end geom.Point, n int, add func(p geom.Point, smooth bool)) {
	for i := 1; i < n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		a, b, c, d := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
		add(geom.Point{
			X: float64(a*p0.X) + float64(b*c1.X) + float64(c*c2.X) + float64(d*end.X),
			Y: float64(a*p0.Y) + float64(b*c1.Y) + float64(c*c2.Y) + float64(d*end.Y),
		}, true)
	}
	add(end, false)
}
