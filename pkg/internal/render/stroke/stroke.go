package stroke

import (
	"errors"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// Cap is a line cap style, numbered as the operand of the J operator (ISO
// 32000-1, 8.4.3.3, Table 54).
type Cap int

// The line cap styles.
const (
	// ButtCap squares the stroke off at the endpoint.
	ButtCap Cap = 0
	// RoundCap ends the stroke with a semicircle of the line width.
	RoundCap Cap = 1
	// SquareCap extends the stroke by half the line width past the endpoint.
	SquareCap Cap = 2
)

// Join is a line join style, numbered as the operand of the j operator (ISO
// 32000-1, 8.4.3.4, Table 55).
type Join int

// The line join styles.
const (
	// MiterJoin extends the outer edges until they meet, unless the miter
	// limit turns the corner into a bevel.
	MiterJoin Join = 0
	// RoundJoin rounds the outer corner with an arc of the line width.
	RoundJoin Join = 1
	// BevelJoin cuts the outer corner with a straight edge.
	BevelJoin Join = 2
)

// DefaultMiterLimit is the initial miter limit of the graphics state (ISO
// 32000-1, 8.4.1, Table 52).
const DefaultMiterLimit = 10.0

// DefaultTolerance is the device-space flattening tolerance, in pixels,
// [Outline] uses when the caller passes none. A quarter pixel keeps the
// error of a curve or a round join below what anti-aliasing shows.
const DefaultTolerance = 0.25

// hairlineWidth is the device-space width of a zero-width line: ISO 32000-1,
// 8.4.3.2 makes a line width of 0 the thinnest line the device renders, one
// device pixel.
const hairlineWidth = 1.0

// Style holds the stroke parameters of the graphics state (ISO 32000-1,
// 8.4.3). Width and the dash lengths are in user space.
type Style struct {
	// Width is the line width (8.4.3.2). Zero is the thinnest line the device
	// can render; a negative or non-finite width is rejected.
	Width float64
	// Cap is the line cap style (8.4.3.3). An unknown value strokes as
	// [ButtCap].
	Cap Cap
	// Join is the line join style (8.4.3.4). An unknown value strokes as
	// [MiterJoin].
	Join Join
	// MiterLimit bounds the ratio of the miter length to the line width
	// (8.4.3.5). A value below 1 bevels every corner; NaN strokes with
	// [DefaultMiterLimit].
	MiterLimit float64
	// Dash is the dash array and DashPhase the dash phase (8.4.3.6). An empty
	// array strokes a solid line, and so does one that is all zero or holds a
	// negative or non-finite length. A non-finite phase counts as zero.
	Dash      []float64
	DashPhase float64
}

// Outline returns the device-space outline of path stroked with s, path being
// in user space and ctm mapping user space to device space. Fill the outline
// with the nonzero winding rule. tolerance is the largest distance, in device
// pixels, between a flattened curve or arc and the exact one; a value that is
// not positive and finite selects [DefaultTolerance]. A curve or a full turn
// takes 4096 chords at the most, and lies further from the exact one where it
// needs more.
//
// A subpath of a single point, closed or made of coincident points, paints a
// filled circle with round caps and nothing otherwise (8.5.3.2); a lone
// MoveTo paints nothing. A zero-length dash paints its caps: a circle with
// round caps, a square along the path with square caps (8.4.3.6). Open
// subpaths get caps at both ends, closed ones a join at their start. Each
// subpath restarts the dash pattern (8.4.3.6).
//
// The points are held to the memory mem has left: an outline of more, as one
// of millions of dashes is, refuses mem ([limits.Budget.Refuse]) and returns that
// refusal. What is left is all a caller checks: it charges what it keeps of the
// outline. A nil mem has the default limit, and the error is then
// [ErrTooComplex].
//
// Outline returns [ErrInvalidStyle] for a negative or non-finite width,
// [ErrNonFinite] for a non-finite point or matrix entry, and [ErrMalformedPath]
// for a path whose steps consume more points than it holds. A ctm whose linear
// part is zero yields an empty outline, whatever the steps of the path.
func Outline(mem *limits.Budget, path geom.Path, s Style, ctm geom.Matrix, tolerance float64) (geom.Path, error) {
	for {
		points := mem.Left() / pointCost
		out, err := OutlineWithin(path, s, ctm, tolerance, intconv.Clamp(points))
		held := int64(len(out.Pts))
		if errors.Is(err, ErrTooComplex) {
			if mem == nil {
				return geom.Path{}, err
			}
			// The charge may take back the tags the account holds: the outline
			// is then tried again in the memory they leave.
			held = points + 1
		} else if err != nil {
			return geom.Path{}, err
		}
		if err := mem.ChargeUnits(held, pointCost, "the outline of a stroke"); err != nil {
			return geom.Path{}, err
		}
		mem.Release(held * pointCost)
		if err == nil {
			return out, nil
		}
	}
}

// OutlineWithin is [Outline] with an outline of at most points points, past which
// it fails with [ErrTooComplex], for a caller that draws a path of more another
// way ([NewStream]).
func OutlineWithin(path geom.Path, s Style, ctm geom.Matrix, tolerance float64, points int) (geom.Path, error) {
	pn, err := newPen(path, s, ctm, tolerance)
	if err != nil {
		return geom.Path{}, err
	}
	if pn.stretch == 0 {
		// A CTM whose linear part is zero maps every stroke onto one point.
		return geom.Path{}, nil
	}
	pieces, err := flatten(path, pn.userTol, points)
	if err != nil {
		return geom.Path{}, fmt.Errorf("flattening the stroked path: %w", err)
	}
	if pn.dashed {
		pieces, err = pn.pattern.apply(pieces, points)
		if err != nil {
			return geom.Path{}, fmt.Errorf("dashing the stroked path: %w", err)
		}
	}
	st := pn.stroker(points)
	for _, pc := range pieces {
		st.piece(pn.place(pc))
		if st.over {
			return geom.Path{}, fmt.Errorf("outline exceeds %d points: %w", points, ErrTooComplex)
		}
	}
	for _, p := range st.out.Pts {
		if !finite(p.X) || !finite(p.Y) {
			return geom.Path{}, fmt.Errorf("outline point %v: %w", p, ErrNonFinite)
		}
	}
	return st.out, nil
}

// pen is a [Style] checked and made ready under a matrix.
type pen struct {
	style   Style
	ctm     geom.Matrix
	stretch float64 // [maxStretch] of ctm
	// tol is the flattening tolerance in device space, userTol in user space.
	tol, userTol float64
	pattern      dashPattern
	dashed       bool
}

// newPen checks path, s and ctm as [Outline] says.
func newPen(path geom.Path, s Style, ctm geom.Matrix, tolerance float64) (pen, error) {
	if !finite(s.Width) || s.Width < 0 {
		return pen{}, fmt.Errorf("line width %v: %w", s.Width, ErrInvalidStyle)
	}
	for _, v := range ctm {
		if !finite(v) {
			return pen{}, fmt.Errorf("transform %v: %w", ctm, ErrNonFinite)
		}
	}
	for _, p := range path.Pts {
		if !finite(p.X) || !finite(p.Y) {
			return pen{}, fmt.Errorf("path point %v: %w", p, ErrNonFinite)
		}
	}
	if !finite(tolerance) || tolerance <= 0 {
		tolerance = DefaultTolerance
	}
	stretch := maxStretch(ctm)
	if !finite(stretch) {
		return pen{}, fmt.Errorf("transform %v overflows: %w", ctm, ErrNonFinite)
	}
	if math.IsNaN(s.MiterLimit) {
		s.MiterLimit = DefaultMiterLimit
	}
	// Tables 54 and 55 define styles 0 to 2 only; any other value strokes as
	// the initial style of the graphics state (Table 52).
	if s.Cap < ButtCap || s.Cap > SquareCap {
		s.Cap = ButtCap
	}
	if s.Join < MiterJoin || s.Join > BevelJoin {
		s.Join = MiterJoin
	}
	pn := pen{style: s, ctm: ctm, stretch: stretch, tol: tolerance, userTol: tolerance / stretch}
	pn.pattern, pn.dashed = newDashPattern(s.Dash, s.DashPhase)
	return pn, nil
}

// hairline reports whether the pen draws the thinnest line, one device pixel
// wide whatever the CTM: it is then applied in device space to the mapped centre
// line. The dash pattern is laid out in user space all the same, where 8.4.3.6
// measures it.
func (pn *pen) hairline() bool { return pn.style.Width == 0 }

// stroker returns the stroker of the pen, whose outline holds at most points
// points.
func (pn *pen) stroker(points int) stroker {
	st := stroker{
		half:  pn.style.Width / 2,
		cap:   pn.style.Cap,
		join:  pn.style.Join,
		limit: pn.style.MiterLimit,
		tol:   pn.userTol,
	}
	st.m, st.most = pn.ctm, points
	if pn.hairline() {
		st.half, st.tol, st.m = hairlineWidth/2, pn.tol, geom.Identity
	}
	return st
}

// place returns pc in the space the stroker of the pen strokes in.
func (pn *pen) place(pc piece) piece {
	if pn.hairline() {
		return pc.transform(pn.ctm)
	}
	return pc
}

// maxStretch returns the largest factor by which the linear part of m
// lengthens a vector: its largest singular value. A user-space error e
// becomes at most e times this in device space.
func maxStretch(m geom.Matrix) float64 {
	s := float64(m[0]*m[0]) + float64(m[1]*m[1]) + float64(m[2]*m[2]) + float64(m[3]*m[3])
	det := m.Det()
	disc := float64(s*s) - float64(4*det*det)
	if disc < 0 {
		disc = 0
	}
	return math.Sqrt((s + math.Sqrt(disc)) / 2)
}

func finite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
