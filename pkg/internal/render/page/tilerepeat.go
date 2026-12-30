package page

import (
	"fmt"
	"image"
	"math"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/render/blend"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// A tiling pattern of more cells than [maxCellRuns] in one painting. Its content
// runs once, into a raster of what one cell inks, and the raster is folded over
// itself at the steps ([renderer.repeatCell]): the cost follows the pixels a cell
// inks, whatever the number of cells. The steps lie on whole pixels, as they do
// in a tile, so each cell is the same raster moved.
//
// The cells composite as Normal source over: one that blends its content in
// another mode (ISO 32000-1, 11.3.5) blends it within the cell, not with the
// cells under it.

// inkGrid is the side, in pixels, of the raster [renderer.inkBox] finds what a
// cell inks on.
const inkGrid = 256

// gathered returns tp with each step that maps to less than half a device pixel,
// u and v the two on the device, taken as many times as fit a pixel, and how
// many cells of tp then share one place in its repeats. A pattern whose cells
// overlap too seldom to pass [maxCellRuns] is returned as it is.
func gathered(tp *tilingPattern, u, v geom.Point) *tilingPattern {
	across := math.Abs((tp.bbox.Max.X-tp.bbox.Min.X)/tp.xStep) + 1
	down := math.Abs((tp.bbox.Max.Y-tp.bbox.Min.Y)/tp.yStep) + 1
	if across*down <= maxCellRuns {
		return tp
	}
	fit := func(step geom.Point, cells float64) float64 {
		// No more than overlap: the others leave the pixel to the next step.
		return max(1, min(math.Floor(1/detmath.Hypot(step.X, step.Y)), cells))
	}
	nx, ny := fit(u, across), fit(v, down)
	out := *tp
	out.xStep, out.yStep = float64(nx*tp.xStep), float64(ny*tp.yStep)
	out.repeats = float64(nx * ny)
	return &out
}

// latticeSource draws the cells of tp that cover cov where the pattern's own
// axes are the raster's, a step w or h pixels, and has them read back through
// the matrix p from pattern space to device space, as a tile is. The raster
// holds one period, or what cov shows of it when that is less.
func (r *renderer) latticeSource(s *scope, tp *tilingPattern, resources ast.PdfDict, p geom.Matrix, w, h float64, cov image.Rectangle) (*patternSource, error) {
	inv, ok := p.Invert()
	if !ok {
		return nil, nil // a matrix that does not invert paints nothing
	}
	m := geom.Matrix{w / tp.xStep, 0, 0, h / tp.yStep, 0, 0}
	from := inv.Mul(m)
	shown := regionIn(from, float64(cov.Min.X), float64(cov.Min.Y), float64(cov.Dx()), float64(cov.Dy()))
	// span returns where the raster starts on one axis and its size. The reading
	// reaches a pixel past the point it reads.
	span := func(lo, hi, period float64) (float64, float64) {
		lo, hi = math.Floor(lo)-1, math.Ceil(hi)+1
		if !(hi-lo < period) {
			return 0, period
		}
		return lo, hi - lo
	}
	x, width := span(shown.Min.X, shown.Max.X, w)
	y, height := span(shown.Min.Y, shown.Max.Y, h)
	if !(width*height <= float64(r.budget)) {
		return nil, pastRenderPixels(fmt.Errorf("a pattern raster of %.0f by %.0f pixels, more than %d", width, height, r.budget))
	}
	shift := geom.Matrix{1, 0, 0, 1, -x, -y}
	t, release, err := r.tile(s, tp, resources, m.Mul(shift), int(width), int(height)) // fits int: their product is at most the budget
	if err != nil || t == nil {
		return nil, err
	}
	return &patternSource{canvas: t, release: release, fromDevice: from.Mul(shift)}, nil
}

// repeatCell paints into dst every cell of tp that overlaps it, as
// [renderer.drawCells] does, by running the content once. toDst maps pattern
// space to dst's pixels, each step to a whole number of them along one axis.
func (r *renderer) repeatCell(s *scope, tp *tilingPattern, resources ast.PdfDict, dst *blend.Group, toDst geom.Matrix) error {
	box, ok, err := r.inkBox(s, tp, resources, toDst)
	if err != nil || !ok {
		return err
	}
	b := regionIn(toDst, box.Min.X, box.Min.Y, box.Max.X-box.Min.X, box.Max.Y-box.Min.Y)
	x, y := math.Floor(b.Min.X), math.Floor(b.Min.Y)
	w, h := math.Ceil(b.Max.X)-x, math.Ceil(b.Max.Y)-y
	if !(w*h <= float64(r.budget)) {
		return pastRenderPixels(fmt.Errorf("a pattern cell of %.0f by %.0f pixels over others, more than %d", w, h, r.budget))
	}
	release, err := r.reserve(int64(w) * int64(h)) // in int64: w*h is at most the budget
	if err != nil {
		return err
	}
	defer release()
	cell, err := blend.NewPage(int(w), int(h), r.budget) // fits int: their product is at most the budget
	if err != nil {
		return pastRenderPixels(fmt.Errorf("pattern cell: %w", err))
	}
	at := toDst.Mul(geom.Matrix{1, 0, 0, 1, -x, -y})
	if err := r.inCell(tp, cell, nil, func(sub *renderer) error {
		return sub.drawCell(s, tp, resources, at)
	}); err != nil {
		return err
	}
	r.work.pixels(int64(w)*int64(h), costPaint)
	src := cell.Canvas()
	if tp.repeats > 1 {
		thicken(src, tp.repeats)
	}

	// The cells of a row lie over one another in the order of i, and the rows
	// in the order of j ([renderer.drawCells]). Source over is associative, so
	// a row is folded first, then the rows, each the same raster.
	size := dst.Bounds().Size()
	u, v := toDst.ApplyVector(geom.Point{X: tp.xStep}), toDst.ApplyVector(geom.Point{Y: tp.yStep})
	across := axis{at: x, side: size.X, step: u.X}
	down := axis{at: y, side: size.Y, step: v.Y}
	columnsFirst := math.Abs(u.X) >= math.Abs(u.Y)
	if !columnsFirst {
		across.step, down.step = v.X, u.Y
	}
	for _, columns := range []bool{columnsFirst, !columnsFirst} {
		width, height, fold := src.Width, down.size(), down.foldRows
		if columns {
			width, height, fold = across.size(), src.Height, across.foldColumns
		}
		freed, err := r.reserve(int64(width) * int64(height)) // in int64: two sides of rasters
		if err != nil {
			return err
		}
		defer freed()
		folded, err := surface.NewCanvas(width, height, r.budget)
		if err != nil {
			return pastRenderPixels(fmt.Errorf("pattern cell: %w", err))
		}
		fold(folded, src)
		src = folded
		if err := r.ctx.Err(); err != nil {
			return fmt.Errorf("repeating a pattern cell: %w", err)
		}
	}
	out := dst.Canvas()
	dst.Touch(dst.Bounds())
	for y := range size.Y {
		fy, ok := down.fold(float64(y))
		if !ok {
			continue
		}
		for x := range size.X {
			if fx, ok := across.fold(float64(x)); ok {
				copy(out.Pix[4*(y*out.Width+x):][:4], src.Pix[4*(fy*src.Width+fx):]) // fits int: pixels of the two rasters
			}
		}
	}
	return nil
}

// axis is one axis of a raster cells repeat over: the raster's side, where the
// first cell starts on it and the step to the next, all in whole pixels.
type axis struct {
	at   float64
	side int
	step float64
}

// size returns how many pixels a period of the axis takes, or the whole side
// when that is less.
func (a axis) size() int {
	return intconv.Clamp(int64(min(math.Abs(math.Round(a.step)), float64(a.side))))
}

// fold returns the pixel of the first period that pixel x repeats, false when
// it falls past the raster's side, where no cell reaches it.
func (a axis) fold(x float64) (int, bool) {
	period := math.Abs(math.Round(a.step))
	at := math.Mod(x, period)
	if at < 0 {
		at += period
	}
	return int(at), at < float64(a.side) // fits int: read only below the side
}

// foldColumns composites into out, a raster of the axis's size, the columns of
// src that repeat at one place.
func (a axis) foldColumns(out, src *surface.Canvas) {
	for i := range src.Width {
		x := i
		if a.step > 0 {
			// The next cell lies one step to the right: what it puts here is
			// further to its left, and over.
			x = src.Width - 1 - i
		}
		to, ok := a.fold(a.at + float64(x))
		if !ok {
			continue
		}
		for y := range src.Height {
			over(out.Pix[4*(y*out.Width+to):][:4], src.Pix[4*(y*src.Width+x):][:4]) // fits int: pixels of the two rasters
		}
	}
}

// foldRows is [axis.foldColumns] for the rows.
func (a axis) foldRows(out, src *surface.Canvas) {
	for i := range src.Height {
		y := i
		if a.step > 0 {
			y = src.Height - 1 - i
		}
		to, ok := a.fold(a.at + float64(y))
		if !ok {
			continue
		}
		row := src.Pix[4*y*src.Width:][:4*src.Width] // fits int: a row of src
		at := out.Pix[4*to*out.Width:][:4*out.Width] // fits int: a row of out
		for x := 0; x < len(row); x += 4 {
			over(at[x:x+4], row[x:x+4])
		}
	}
}

// over composites the pixel src over dst.
func over(dst, src []float32) {
	if src[3] <= 0 {
		return
	}
	keep := 1 - min(1, src[3])
	for c := range 4 {
		dst[c] = src[c] + float32(dst[c]*keep)
	}
}

// thicken composites c over itself until it lies n times: a pixel of alpha a
// then has the alpha 1-(1-a)^n, and its colour.
func thicken(c *surface.Canvas, n float64) {
	for i := 0; i < len(c.Pix); i += 4 {
		a := float64(c.Pix[i+3])
		if a <= 0 || a >= 1 {
			continue
		}
		through, base := 1.0, 1-a
		for k := n; k >= 1 && through > 0; k = math.Floor(k / 2) {
			if math.Mod(k, 2) == 1 {
				through *= base
			}
			base *= base
		}
		for k := range 4 {
			c.Pix[i+k] = float32(float64(c.Pix[i+k]) * (1 - through) / a)
		}
	}
}

// inkBox returns a part of tp's /BBox that holds what a cell paints, false when
// a cell paints nothing. A /BBox often reaches far past the content, to
// ±32767 for some producers, and a raster of it all would cost the emptiness.
// The content runs over the box shrunk to [inkGrid] pixels, painting nothing:
// what each element may touch is gathered, and the box found is searched again
// while it shrinks. toDst says how many pixels the box takes.
func (r *renderer) inkBox(s *scope, tp *tilingPattern, resources ast.PdfDict, toDst geom.Matrix) (geom.Rect, bool, error) {
	clamp := func(p geom.Point) geom.Point {
		return geom.Point{X: max(-maxBBoxCoordinate, min(p.X, maxBBoxCoordinate)), Y: max(-maxBBoxCoordinate, min(p.Y, maxBBoxCoordinate))}
	}
	box := geom.Rect{Min: clamp(tp.bbox.Min), Max: clamp(tp.bbox.Max)}
	for {
		w, h := box.Max.X-box.Min.X, box.Max.Y-box.Min.Y
		if !(w > 0) || !(h > 0) {
			return geom.Rect{}, false, nil
		}
		b := regionIn(toDst, box.Min.X, box.Min.Y, w, h)
		if b.Max.X-b.Min.X <= inkGrid && b.Max.Y-b.Min.Y <= inkGrid {
			return box, true, nil
		}
		grid, err := blend.NewPage(inkGrid, inkGrid, inkGrid*inkGrid)
		if err != nil {
			return geom.Rect{}, false, fmt.Errorf("bounding a pattern cell: %w", err)
		}
		toGrid := geom.Matrix{inkGrid / w, 0, 0, inkGrid / h, -box.Min.X * inkGrid / w, -box.Min.Y * inkGrid / h}
		var ink image.Rectangle
		if err := r.inCell(tp, grid, &ink, func(sub *renderer) error {
			return sub.drawCell(s, tp, resources, toGrid)
		}); err != nil {
			return geom.Rect{}, false, err
		}
		ink = ink.Inset(-1).Intersect(image.Rect(0, 0, inkGrid, inkGrid))
		if ink.Empty() {
			return geom.Rect{}, false, nil
		}
		found := geom.Rect{
			Min: geom.Point{X: box.Min.X + float64(float64(ink.Min.X)*w/inkGrid), Y: box.Min.Y + float64(float64(ink.Min.Y)*h/inkGrid)},
			Max: geom.Point{X: box.Min.X + float64(float64(ink.Max.X)*w/inkGrid), Y: box.Min.Y + float64(float64(ink.Max.Y)*h/inkGrid)},
		}
		if (found.Max.X-found.Min.X)*(found.Max.Y-found.Min.Y) > w*h/2 {
			return found, true, nil
		}
		box = found
	}
}

// bounded records that an element may touch the pixels b, and reports whether
// that is all the renderer does with it: see [renderer.inkBox].
func (r *renderer) bounded(b image.Rectangle) bool {
	if r.ink == nil {
		return false
	}
	*r.ink = r.ink.Union(b)
	return true
}
