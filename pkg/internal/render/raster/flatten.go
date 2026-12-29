package raster

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// maxHeldSegments is the most line segments of one path held flattened: a path
// of more is scanned as a [Stream], a strip of the raster at a time. It bounds
// memory, not what is drawn: each segment, with the side that closes its
// subpath, costs at most six edges of 40 bytes in the scan converter, 30 MB in
// all. A dense vector map holds tens of thousands of segments per path.
const maxHeldSegments = 1 << 17

// maxCurveSegments is the most segments one cubic flattens to at once. A curve
// that asks for more is halved first, and a half that lies outside the raster
// becomes its chord, so a curve with control points at 1e300 costs what it shows
// inside the raster. A curve spanning a 600 dpi page at a 0.1 pixel tolerance
// needs about 500 segments. With no raster to test against the count stops
// there, and the curve is coarser than the tolerance.
const maxCurveSegments = 1 << 12

// streamCurveSegments is [maxCurveSegments] for a path read as a stream: small
// pieces, so a strip of the raster costs the pieces of a curve that reach it.
const streamCurveSegments = 16

// streamRun is how many points of a path read as a stream are gathered before
// they are given away, and stepsPerContextCheck how many path steps are read
// between two looks at the context.
const (
	streamRun            = 1024
	stepsPerContextCheck = 1 << 14
)

// Polyline is one flattened subpath: the points it visits in order, and
// whether the path closed it with h (ISO 32000-1, 8.5.2.1). An open polyline
// is still closed implicitly when filled (8.5.3.1); stroking draws it open.
type Polyline struct {
	Pts    []geom.Point
	Closed bool
}

// Flatten replaces every cubic of p by line segments that stay within
// tolerance of the curve, in the units of p's coordinates, and returns the
// subpaths as polylines. It fails with [ErrInvalidPath] on an unknown
// operation, an operation missing its points, a coordinate that is not finite,
// or a tolerance that is not positive and finite.
func Flatten(ctx context.Context, p geom.Path, tolerance float64) ([]Polyline, error) {
	f := flattener{tol: tolerance, curve: maxCurveSegments, held: math.MaxInt}
	if err := f.run(ctx, p); err != nil {
		return nil, err
	}
	return f.out, nil
}

// flattener walks a path and builds its polylines. cull, when set, is the
// raster rectangle: a cubic whose control hull lies wholly above, below, left
// or right of it flattens to its chord, since it cannot cover a pixel (see
// [geom.Rect.Outside]). curve is the most segments a cubic flattens to at once.
//
// With emit set the subpaths are not kept: emit gets their points in runs, each
// run starting at the last point of the one before it, and the last run of a
// subpath ends at its first point. Without it, run fails with [errNotHeld]
// past held segments.
type flattener struct {
	tol      float64
	cull     *geom.Rect
	curve    float64
	held     int
	emit     func([]geom.Point)
	given    []geom.Point
	out      []Polyline
	segments int
}

// errNotHeld reports a path of more segments than the flattener may hold.
var errNotHeld = errors.New("path not held flattened")

func (f *flattener) run(ctx context.Context, p geom.Path) error {
	if !numeric.PositiveFinite(f.tol) {
		return fmt.Errorf("%w: flattening tolerance %v", ErrInvalidPath, f.tol)
	}
	// pts holds the points of the open subpath, none when no subpath is open.
	// The subpaths are built in turn in one buffer, on the stack for a glyph,
	// and copied out at their length: a clip holds its polylines as long as it
	// lasts, so they carry no spare capacity.
	var (
		ptBuf    [64]geom.Point
		polyBuf  [4]Polyline
		start    geom.Point
		hasStart bool
		pi       int
		// first is the first point of the open subpath, whose run may be gone.
		first geom.Point
	)
	pts, out := ptBuf[:0], polyBuf[:0]
	end := func(closed bool) {
		switch {
		case len(pts) == 0:
		case f.emit != nil:
			f.give(pts, first)
			pts = pts[:0]
		default:
			out = append(out, Polyline{Pts: append([]geom.Point(nil), pts...), Closed: closed})
			pts = pts[:0]
		}
	}
	// begin opens a new polyline at pt. Per ISO 32000-1, 8.5.2.1, a segment
	// appended after h starts a new subpath at the closed one's start, and a
	// segment with no current point (a malformed m-less path) starts at its
	// own first point instead of failing the whole path.
	begin := func(pt geom.Point) {
		end(false)
		first = pt
		pts = append(pts, pt)
	}
	for i, op := range p.Ops {
		if i%stepsPerContextCheck == stepsPerContextCheck-1 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("flattening a path: %w", err)
			}
		}
		need := 0
		switch op {
		case geom.MoveTo, geom.LineTo:
			need = 1
		case geom.CubicTo:
			need = 3
		case geom.Close:
		default:
			return fmt.Errorf("%w: unknown path operation %d at step %d", ErrInvalidPath, op, i)
		}
		if pi+need > len(p.Pts) {
			return fmt.Errorf("%w: step %d needs %d points, %d left", ErrInvalidPath, i, need, len(p.Pts)-pi)
		}
		args := p.Pts[pi : pi+need]
		pi += need
		for _, pt := range args {
			if !finite(pt) {
				return fmt.Errorf("%w: coordinate (%v, %v) at step %d", ErrInvalidPath, pt.X, pt.Y, i)
			}
		}
		switch op {
		case geom.MoveTo:
			begin(args[0])
			start, hasStart = args[0], true
		case geom.LineTo, geom.CubicTo:
			if len(pts) == 0 {
				if hasStart {
					begin(start)
				} else {
					begin(args[0])
					start, hasStart = args[0], true
				}
			}
			if op == geom.LineTo {
				pts = f.add(pts, args[0])
			} else {
				pts = f.cubic(pts, pts[len(pts)-1], args[0], args[1], args[2])
			}
			switch {
			case f.emit == nil:
				if f.segments > f.held {
					return errNotHeld
				}
			case len(pts) >= streamRun:
				f.give(pts)
				pts = append(pts[:0], pts[len(pts)-1])
			}
		case geom.Close:
			end(true)
		}
	}
	end(false)
	f.out = append([]Polyline(nil), out...)
	return nil
}

// give hands pts, then more, to emit in a buffer of its own, so the points of a
// path held flattened stay on the stack of run.
func (f *flattener) give(pts []geom.Point, more ...geom.Point) {
	f.given = append(append(f.given[:0], pts...), more...)
	f.emit(f.given)
}

func (f *flattener) add(pts []geom.Point, pt geom.Point) []geom.Point {
	f.segments++
	// pts is the buffer run copies each subpath out of, so its spare capacity
	// is never held: doubling it leaves less garbage than append's growth.
	if len(pts) == cap(pts) {
		pts = slices.Grow(pts, len(pts))
	}
	return append(pts, pt)
}

// cubic appends the flattening of the Bézier p0 p1 p2 p3. The segment count
// comes from Wang's bound: n uniform steps keep the chords within
// 3/4 · M / n² of the curve, M the larger second difference of the
// control points, so n = ceil(sqrt(0.75 · M / tol)) meets the tolerance.
// Uniform steps keep the output a pure function of the input. A curve of too
// many is halved instead (see [maxCurveSegments]).
func (f *flattener) cubic(pts []geom.Point, p0, p1, p2, p3 geom.Point) []geom.Point {
	pts, whole := f.piece(pts, p0, p1, p2, p3, f.cull != nil)
	if whole {
		return pts
	}
	geom.HalveCurve([4]geom.Point{p0, p1, p2, p3}, geom.MaxCurveHalvings, func(c [4]geom.Point, last bool) bool {
		var done bool
		pts, done = f.piece(pts, c[0], c[1], c[2], c[3], !last)
		return done
	})
	return pts
}

// piece appends the flattening of one cubic, or reports false when it takes
// f.curve segments or more and halve lets it be halved.
func (f *flattener) piece(pts []geom.Point, p0, p1, p2, p3 geom.Point, halve bool) ([]geom.Point, bool) {
	if f.cull != nil && f.cull.Outside(p0, p1, p2, p3) {
		return f.add(pts, p3), true
	}
	// Halving the terms delays overflow. A difference that still overflows is
	// infinite, which takes the cap below.
	dd := max(
		detmath.Hypot(float64(p0.X/2)-p1.X+float64(p2.X/2), float64(p0.Y/2)-p1.Y+float64(p2.Y/2)),
		detmath.Hypot(float64(p1.X/2)-p2.X+float64(p3.X/2), float64(p1.Y/2)-p2.Y+float64(p3.Y/2)),
	)
	n := 1
	if est := math.Ceil(math.Sqrt(1.5 * dd / f.tol)); est >= f.curve || math.IsNaN(est) {
		if halve {
			return pts, false
		}
		n = int(f.curve)
	} else if est > 1 {
		n = int(est)
	}
	for i := 1; i < n; i++ {
		t := float64(i) / float64(n)
		pts = f.add(pts, bezier(p0, p1, p2, p3, t))
	}
	return f.add(pts, p3), true
}

// bezier evaluates the cubic at t in Bernstein form, which stays finite for
// finite control points.
func bezier(p0, p1, p2, p3 geom.Point, t float64) geom.Point {
	u := 1 - t
	b0, b1, b2, b3 := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
	return geom.Point{
		X: float64(b0*p0.X) + float64(b1*p1.X) + float64(b2*p2.X) + float64(b3*p3.X),
		Y: float64(b0*p0.Y) + float64(b1*p1.Y) + float64(b2*p2.Y) + float64(b3*p3.Y),
	}
}

func finite(p geom.Point) bool {
	return !math.IsNaN(p.X) && !math.IsInf(p.X, 0) && !math.IsNaN(p.Y) && !math.IsInf(p.Y, 0)
}
