package raster

import (
	"cmp"
	"fmt"
	"image"
	"math"
	"slices"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// FillRule selects how the winding number of a point decides whether it is
// inside a path (ISO 32000-1, 8.5.3.3).
type FillRule uint8

const (
	// NonZero paints a point whose winding number is not zero (8.5.3.3.2):
	// f, F, B, b and W.
	NonZero FillRule = iota
	// EvenOdd paints a point crossed an odd number of times (8.5.3.3.3): f*,
	// B*, b* and W*.
	EvenOdd
)

// FillTolerance is the distance, in device pixels, a flattened curve may
// stray from the true one when filled. The edge of a filled curve moves by no
// more than that, which can change a pixel it crosses by more than one step of
// an 8-bit value.
const FillTolerance = 0.1

// subBands is the number of uniform bands each pixel row is cut into, on top
// of the cuts at vertices. Bands between vertices give a row its exact area
// for edges that do not cross, though not always each pixel its exact share of
// it; this bounds the error where two edges cross inside a row to a quarter of
// a pixel in height.
const subBands = 4

// maxRowVertexCuts caps the vertex cuts added to one pixel row. Anti-DoS
// guard, not spec-mandated: each cut is a band that scans every active edge,
// so thousands of vertices in one row (a crafted zigzag) would cost their
// square. Past the cap the remaining vertices add no cut, so only the uniform
// bands bound the error there, an approximation of under a quarter pixel. A
// flattened circle puts at most a few vertices in a row; only glyph-scale
// detail at low resolution nears 64.
const maxRowVertexCuts = 64

// maxRowCuts is the most band boundaries [rowCuts] gives a row.
const maxRowCuts = subBands + 1 + maxRowVertexCuts

// stackCrossings is how many active edges and crossings of a row are held on
// the stack, enough for the rows of most glyphs; more go to the heap.
const stackCrossings = 16

// stackEdges and stackRow are how many edges of a path, and values of the two
// row sums of its box, [Fill] holds on the stack: a rule or a simple glyph of
// body text stays within both, and then costs neither allocation.
const (
	stackEdges = 64
	stackRow   = 2*32 + 1
)

// Coverage is the anti-aliased coverage of a filled path over the pixels
// X ≤ x < X+Width, Y ≤ y < Y+Height of a raster, rows top to bottom; pixels
// outside that box have none. Values are in [0, 1].
type Coverage struct {
	X, Y, Width, Height int
	A                   []float32
}

// At returns the coverage of raster pixel (x, y), zero outside the box.
func (c *Coverage) At(x, y int) float32 {
	x -= c.X
	y -= c.Y
	if x < 0 || y < 0 || x >= c.Width || y >= c.Height {
		return 0
	}
	return c.A[y*c.Width+x]
}

// Empty reports whether the box holds no pixel. A box that holds pixels may
// still give every one of them zero coverage.
func (c *Coverage) Empty() bool {
	return c.Width == 0 || c.Height == 0
}

// edge is one straight piece of a path inside the raster, oriented top to
// bottom (y0 < y1); dir is +1 for a piece the path walks downwards.
type edge struct {
	x0, y0, x1, y1 float64
	dir            int
}

type crossing struct {
	x   float64
	dir int
}

// Fill computes the coverage of path, in device space, over a raster of
// width × height pixels whose pixel (0, 0) spans [0, 1) × [0, 1), under rule.
// Every subpath is closed implicitly (ISO 32000-1, 8.5.3.1). When clip is not
// nil the coverage is multiplied by it, and it must be width × height.
//
// width and height are the size of a surface the caller allocated under its
// pixel budget: the coverage holds at most that many values. The work is
// O(E·R) for E edges each spanning R rows. Before any row is scanned, parts
// of the path above or below the raster are cut away and parts left or right
// of it are pushed onto its sides, so no row outside the raster is scanned
// and coordinates far off the page cannot overflow.
//
// Fill fails with [ErrSizeMismatch] on a width or height that is not positive
// or is above [math.MaxInt32], or on a clip of another size. It fails with
// [ErrInvalidPath] on a rule that is neither [NonZero] nor [EvenOdd], a
// coordinate that is not finite, an unknown path operation or one missing its
// points, and with [ErrTooComplex] on a path that flattens to more segments
// than the rasterizer accepts.
func Fill(path geom.Path, rule FillRule, width, height int, clip *surface.Mask) (*Coverage, error) {
	var buf [stackEdges]edge
	edges, err := fillEdges(buf[:0], path, rule, width, height, clip)
	if err != nil {
		return nil, err
	}
	if len(edges) == 0 {
		return &Coverage{}, nil
	}
	box := edgeBounds(edges)
	if box.Empty() {
		return &Coverage{}, nil
	}
	cov := &Coverage{X: box.Min.X, Y: box.Min.Y, Width: box.Dx(), Height: box.Dy()}
	cov.A = make([]float32, cov.Width*cov.Height) // fits int: edges clipped to the raster: <= w*h <= MaxRenderPixels (page group)
	scan(edges, box, rule, clip, cov.A, cov.Width)
	return cov, nil
}

// fillEdges checks the arguments of [Fill] and returns the edges of path
// inside the raster, held in buf when it has room for them.
func fillEdges(buf []edge, path geom.Path, rule FillRule, width, height int, clip *surface.Mask) ([]edge, error) {
	if width <= 0 || height <= 0 || width > math.MaxInt32 || height > math.MaxInt32 {
		return nil, fmt.Errorf("%w: raster %dx%d", ErrSizeMismatch, width, height)
	}
	if clip != nil && (clip.Width != width || clip.Height != height) {
		return nil, fmt.Errorf("%w: %dx%d clip on a %dx%d raster", ErrSizeMismatch, clip.Width, clip.Height, width, height)
	}
	s := Shape{rule: rule, width: width, height: height}
	if err := s.flatten(path); err != nil {
		return nil, err
	}
	return s.edgesIn(buf, image.Rect(0, 0, width, height)), nil
}

// flatten checks the raster and the rule of s, and sets its polylines to
// path flattened for that raster. It does not compute the edges of s.
func (s *Shape) flatten(path geom.Path) error {
	width, height, rule := s.width, s.height, s.rule
	if width <= 0 || height <= 0 || width > math.MaxInt32 || height > math.MaxInt32 {
		return fmt.Errorf("%w: raster %dx%d", ErrSizeMismatch, width, height)
	}
	if rule != NonZero && rule != EvenOdd {
		return fmt.Errorf("%w: unknown fill rule %d", ErrInvalidPath, rule)
	}
	view := geom.Rect{Max: geom.Point{X: float64(width), Y: float64(height)}}
	f := flattener{tol: FillTolerance, cull: &view}
	if err := f.run(path); err != nil {
		return fmt.Errorf("flattening the fill path: %w", err)
	}
	s.polys = f.out
	return nil
}

// Shape is a path flattened once, in device space, over a raster of width ×
// height pixels, whose coverage under its fill rule [Shape.CoverageIn]
// computes over any part of the raster. A clipping path that holds back a few
// small elements of a large page costs their rows rather than the page's.
//
// A Shape is immutable and safe for concurrent use.
type Shape struct {
	polys         []Polyline
	rule          FillRule
	width, height int
	// sorted holds the edges inside the raster in the order [scan] sorts
	// them, and bounds the box scan computes the coverage over.
	sorted []edge
	bounds image.Rectangle
	// samples holds the segments [Shape.SampleIn] reads, made on its first
	// call.
	samples     []sampleSeg
	samplesOnce sync.Once
}

// NewShape flattens path for coverage under rule over a raster of width ×
// height pixels, as [Fill] flattens it.
//
// NewShape fails with [ErrSizeMismatch] on a width or height that is not
// positive or is above [math.MaxInt32], with [ErrInvalidPath] on a rule that
// is neither [NonZero] nor [EvenOdd], a coordinate that is not finite, an
// unknown path operation or one missing its points, and with [ErrTooComplex]
// on a path that flattens to more segments than the rasterizer accepts.
func NewShape(path geom.Path, rule FillRule, width, height int) (*Shape, error) {
	s := &Shape{rule: rule, width: width, height: height}
	if err := s.flatten(path); err != nil {
		return nil, err
	}
	if edges := s.edgesIn(nil, image.Rect(0, 0, width, height)); len(edges) > 0 {
		sortEdges(edges)
		s.sorted = edges
		s.bounds = edgeBounds(edges)
	}
	return s, nil
}

// Bounds returns the pixels the shape's coverage can be above zero at: the
// box [Fill] computes the coverage over.
func (s *Shape) Bounds() image.Rectangle {
	return s.bounds
}

// CoverageIn returns the coverage of the shape over box cut to the raster,
// row by row, each value multiplied by the matching value of clip when clip
// is not nil, as [Fill] multiplies by its clip mask. clip holds a value per
// pixel of the cut box, in the same order: where box reaches outside the
// raster, clip is laid out over their intersection, not over box. The values
// are those [Fill] computes over the whole raster, bit for bit: each row of
// the cut box is scanned as Fill scans it, with the same edges, bands and
// sums, and only the pixels of the box are kept. The work is that of the
// box's rows, not the raster's.
func (s *Shape) CoverageIn(box image.Rectangle, clip []float32) []float32 {
	box = box.Intersect(image.Rect(0, 0, s.width, s.height))
	out := make([]float32, box.Dx()*box.Dy()) // fits int: box cut to the raster, w*h <= MaxRenderPixels (page group allocated)
	part := box.Intersect(s.bounds)
	if part.Empty() {
		return out
	}
	edges := s.sorted
	bx0, bx1 := s.bounds.Min.X, s.bounds.Max.X
	rows := make([]float64, 2*(bx1-bx0)+1) // fits int: s.bounds is within the raster, whose page group is allocated
	acc, diff := rows[:bx1-bx0], rows[bx1-bx0:]
	var (
		activeBuf [stackCrossings]edge
		cutsBuf   [maxRowCuts]float64
		crossBuf  [stackCrossings]crossing
		next      int
	)
	active, cuts, cross := activeBuf[:0], cutsBuf[:0], crossBuf[:0]
	w := box.Dx()
	for y := part.Min.Y; y < part.Max.Y; y++ {
		top := float64(y)
		bot := top + 1
		// The edges active on the row, in the order scan holds them: the
		// sorted edges that start above its bottom and end below its top.
		kept := active[:0]
		for _, e := range active {
			if e.y1 > top {
				kept = append(kept, e)
			}
		}
		active = kept
		for next < len(edges) && edges[next].y0 < bot {
			if edges[next].y1 > top {
				active = append(active, edges[next])
			}
			next++
		}
		cuts, cross = scanRow(acc, diff, active, cuts, cross, s.rule, bx0, top, bot)
		// The pixels left of the box add to the run alone. Most hold no end
		// of a span, and adding their zero would change nothing.
		var run float64
		skip := part.Min.X - bx0
		for _, d := range diff[:skip] {
			if d != 0 {
				run += d
			}
		}
		at := (y-box.Min.Y)*w - box.Min.X
		for x := skip; x < part.Max.X-bx0; x++ {
			run += diff[x]
			v := float32(min(max(acc[x]+run, 0), 1))
			if clip != nil {
				v *= clip[at+bx0+x]
			}
			out[at+bx0+x] = v
		}
		clear(acc)
		clear(diff)
	}
	return out
}

// sortEdges sorts edges top to bottom, as [scan] does.
func sortEdges(edges []edge) {
	slices.SortFunc(edges, func(p, q edge) int { return cmp.Compare(p.y0, q.y0) })
}

// edgesIn returns the edges of the shape inside box, the parts left or right
// of it pushed onto its sides (see [clipEdge]). They are held in buf when it
// has room for them.
func (s *Shape) edgesIn(buf []edge, box image.Rectangle) []edge {
	view := geom.Rect{
		Min: geom.Point{X: float64(box.Min.X), Y: float64(box.Min.Y)},
		Max: geom.Point{X: float64(box.Max.X), Y: float64(box.Max.Y)},
	}
	edges := buf
	if n := s.edgeCount(view); n > cap(edges) {
		edges = make([]edge, 0, n)
	}
	for _, pl := range s.polys {
		n := len(pl.Pts)
		if n < 2 {
			continue
		}
		for i, a := range pl.Pts {
			edges = clipEdge(edges, a, pl.Pts[(i+1)%n], view)
		}
	}
	return edges
}

// edgeCount estimates how many edges [Shape.edgesIn] makes of view, to size
// them once: one per segment that reaches the rows of view, and one more per
// side the segment crosses. Rounding in a cut at the top or bottom can add a
// crossing the segment did not have, which append makes up for.
func (s *Shape) edgeCount(view geom.Rect) int {
	n := 0
	for _, pl := range s.polys {
		if len(pl.Pts) < 2 {
			continue
		}
		a := pl.Pts[len(pl.Pts)-1]
		for _, b := range pl.Pts {
			if a.Y != b.Y && max(a.Y, b.Y) > view.Min.Y && min(a.Y, b.Y) < view.Max.Y {
				n++
				if (a.X < view.Min.X) != (b.X < view.Min.X) {
					n++
				}
				if (a.X < view.Max.X) != (b.X < view.Max.X) {
					n++
				}
			}
			a = b
		}
	}
	return n
}

// edgeBounds returns the pixels edges span, the box [scan] computes the
// coverage over.
func edgeBounds(edges []edge) image.Rectangle {
	minX, maxX := edges[0].x0, edges[0].x0
	minY, maxY := edges[0].y0, edges[0].y1
	for _, e := range edges {
		minX = min(minX, e.x0, e.x1)
		maxX = max(maxX, e.x0, e.x1)
		minY = min(minY, e.y0)
		maxY = max(maxY, e.y1)
	}
	return image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY)))
}

// clipEdge appends the part of segment a→b inside the raster's rows, with the
// parts left or right of the raster pushed onto its left or right side as
// vertical edges. A vertical edge at x = 0 crosses each row where the
// original did, so pixels right of it see the same winding; at x = width it
// changes nothing inside. Interpolations use the halved form so endpoints
// near the float64 limit stay finite.
func clipEdge(edges []edge, a, b geom.Point, view geom.Rect) []edge {
	if a.Y == b.Y {
		return edges
	}
	dir := 1
	if a.Y > b.Y {
		a, b, dir = b, a, -1
	}
	if b.Y <= view.Min.Y || a.Y >= view.Max.Y {
		return edges
	}
	if a.Y < view.Min.Y {
		a = geom.Point{X: lerp(a.X, b.X, param(a.Y, b.Y, view.Min.Y)), Y: view.Min.Y}
	}
	if b.Y > view.Max.Y {
		b = geom.Point{X: lerp(a.X, b.X, param(a.Y, b.Y, view.Max.Y)), Y: view.Max.Y}
	}
	cuts := [4]float64{0, 0, 0, 1}
	nc := 1
	for _, x := range [2]float64{view.Min.X, view.Max.X} {
		if (a.X < x) != (b.X < x) {
			cuts[nc] = param(a.X, b.X, x)
			nc++
		}
	}
	cuts[nc] = 1
	ts := cuts[:nc+1]
	slices.Sort(ts)
	prev := a
	for i := 1; i < len(ts); i++ {
		next := b
		if ts[i] < 1 {
			next = geom.Point{X: lerp(a.X, b.X, ts[i]), Y: lerp(a.Y, b.Y, ts[i])}
		}
		if next.Y > prev.Y {
			e := edge{x0: prev.X, y0: prev.Y, x1: next.X, y1: next.Y, dir: dir}
			if mid := float64(prev.X/2) + float64(next.X/2); mid <= view.Min.X {
				e.x0, e.x1 = view.Min.X, view.Min.X
			} else if mid >= view.Max.X {
				e.x0, e.x1 = view.Max.X, view.Max.X
			}
			e.x0 = min(max(e.x0, view.Min.X), view.Max.X)
			e.x1 = min(max(e.x1, view.Min.X), view.Max.X)
			edges = append(edges, e)
		}
		prev = next
	}
	return edges
}

// param returns t with lerp(a, b, t) = v, for a ≠ b.
func param(a, b, v float64) float64 {
	return min(max((float64(v/2)-float64(a/2))/(float64(b/2)-float64(a/2)), 0), 1)
}

func lerp(a, b, t float64) float64 {
	return float64(a*(1-t)) + float64(b*t)
}

// scan converts the edges, all inside the raster, into coverage: it writes
// the values of box, their [edgeBounds] and not empty, into dst, row y of the
// box at y*stride, each multiplied by clip, a mask of the raster, when it is
// not nil. It sorts edges and then overwrites them.
func scan(edges []edge, box image.Rectangle, rule FillRule, clip *surface.Mask, dst []float32, stride int) {
	sortEdges(edges)
	bx0, by0, width := box.Min.X, box.Min.Y, box.Dx()

	var rowBuf [stackRow]float64
	rows := rowBuf[:]
	if n := 2*width + 1; n <= len(rowBuf) { // fits int: dst holds a row of width values
		rows = rows[:n]
	} else {
		rows = make([]float64, n)
	}
	acc, diff := rows[:width], rows[width:]
	// The active edges are kept in the front of edges: each one was read from
	// there, so a write never passes next.
	active := edges[:0]
	var (
		cutsBuf  [maxRowCuts]float64
		crossBuf [stackCrossings]crossing
		next     int
	)
	cuts, cross := cutsBuf[:0], crossBuf[:0]
	for row := range box.Dy() {
		top := float64(by0 + row)
		bot := top + 1
		kept := active[:0]
		for _, e := range active {
			if e.y1 > top {
				kept = append(kept, e)
			}
		}
		active = kept
		for next < len(edges) && edges[next].y0 < bot {
			if edges[next].y1 > top {
				active = append(active, edges[next])
			}
			next++
		}
		cuts, cross = scanRow(acc, diff, active, cuts, cross, rule, bx0, top, bot)
		var run float64
		out := dst[row*stride:][:width]
		for x := range acc {
			run += diff[x]
			v := float32(min(max(acc[x]+run, 0), 1))
			if clip != nil {
				v *= clip.A[(by0+row)*clip.Width+bx0+x]
			}
			out[x] = v
			acc[x], diff[x] = 0, 0
		}
		diff[len(acc)] = 0
	}
}

// scanRow adds the coverage the active edges give the row [top, bot) to acc
// and diff, whose index 0 is pixel bx0, band by band (see [rowCuts]), and
// returns the cut and crossing buffers for the next row.
func scanRow(acc, diff []float64, active []edge, cuts []float64, cross []crossing, rule FillRule, bx0 int, top, bot float64) ([]float64, []crossing) {
	cuts = rowCuts(cuts[:0], active, top, bot)
	for i := 1; i < len(cuts); i++ {
		b0, b1 := cuts[i-1], cuts[i]
		h := b1 - b0
		if h <= 0 {
			continue
		}
		ym := float64(b0/2) + float64(b1/2)
		cross = cross[:0]
		for _, e := range active {
			if e.y0 <= ym && ym < e.y1 {
				x := lerp(e.x0, e.x1, (ym-e.y0)/(e.y1-e.y0))
				cross = append(cross, crossing{x: x - float64(bx0), dir: e.dir})
			}
		}
		slices.SortFunc(cross, func(p, q crossing) int { return cmp.Compare(p.x, q.x) })
		winding := 0
		for j := 0; j+1 < len(cross); j++ {
			winding += cross[j].dir
			if inside(rule, winding) {
				addSpan(acc, diff, cross[j].x, cross[j+1].x, h)
			}
		}
	}
	return cuts, cross
}

// rowCuts returns the band boundaries of the row [top, bot): the uniform
// cuts plus every edge endpoint strictly inside the row, up to
// maxRowVertexCuts of them, sorted and deduplicated.
func rowCuts(cuts []float64, active []edge, top, bot float64) []float64 {
	for k := range subBands + 1 {
		cuts = append(cuts, top+float64(float64(k)/subBands))
	}
	extra := 0
	for _, e := range active {
		for _, y := range [2]float64{e.y0, e.y1} {
			if y > top && y < bot && extra < maxRowVertexCuts {
				cuts = append(cuts, y)
				extra++
			}
		}
	}
	if extra > 0 {
		slices.Sort(cuts)
		cuts = slices.Compact(cuts)
	}
	return cuts
}

func inside(rule FillRule, winding int) bool {
	if rule == EvenOdd {
		return winding&1 != 0
	}
	return winding != 0
}

// addSpan adds h times the horizontal coverage of [xa, xb) to the row:
// partial pixels at both ends go to acc, the run of whole pixels between them
// to the difference array diff, so a span costs O(1) whatever its length.
func addSpan(acc, diff []float64, xa, xb, h float64) {
	w := float64(len(acc))
	xa = min(max(xa, 0), w)
	xb = min(max(xb, 0), w)
	if xb <= xa {
		return
	}
	ia, ib := int(xa), int(xb)
	if ia == ib {
		acc[ia] += float64(h * (xb - xa))
		return
	}
	acc[ia] += float64(h * (float64(ia+1) - xa))
	diff[ia+1] += h
	diff[ib] -= h
	if ib < len(acc) {
		acc[ib] += float64(h * (xb - float64(ib)))
	}
}

// Clip intersects the clip cur with the inside of path under rule (W or W*,
// ISO 32000-1, 8.5.4) and returns the result as a new mask; cur is not
// modified. A nil cur stands for the whole raster, the initial clip
// (8.4.1, Table 52). The new mask counts against maxPixels.
//
// Clip fails as [Fill] does: with [ErrSizeMismatch] on the size of the raster
// or of cur, [ErrInvalidPath] on the rule or the path, and [ErrTooComplex] on
// a path of too many segments. It fails with [surface.ErrTooLarge] when the
// raster holds more than maxPixels pixels.
func Clip(path geom.Path, rule FillRule, cur *surface.Mask, width, height int, maxPixels int64) (*surface.Mask, error) {
	edges, err := fillEdges(nil, path, rule, width, height, cur)
	if err != nil {
		return nil, fmt.Errorf("computing the clip path: %w", err)
	}
	m, err := surface.NewMask(width, height, maxPixels)
	if err != nil {
		return nil, fmt.Errorf("allocating the clip mask: %w", err)
	}
	if len(edges) > 0 {
		if box := edgeBounds(edges); !box.Empty() {
			scan(edges, box, rule, cur, m.A[box.Min.Y*width+box.Min.X:], width) // fits int: a pixel of m, which is allocated
		}
	}
	return m, nil
}
