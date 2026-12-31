package page

import (
	"fmt"
	"image"
	"math"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// What a render's work costs, in parts of an operator ([maxRenderOperators]). An
// operator that builds a path or sets a parameter takes about a microsecond, and
// one that paints takes as long as its pixels do: a group, an image or a shading
// the size of the page is tens of thousands of operators. Each cost is what the
// work was measured to take beside an operator that paints nothing.
const (
	costOperator = 1024
	// costClear is a pixel of an offscreen raster made and cleared, or one an
	// element could reach and leaves, or read as one bit of an image. costFill is
	// one covered by a path or a glyph and painted in one colour or from a tile, or
	// a sample read from the data of an image.
	costClear = 1
	costFill  = 4
	// costPaint is a pixel of an image, a shading, or an element or a group
	// composited with what lies under it.
	costPaint = 16
	// costSample is what a sample of an image takes more when a codec computes it
	// from its neighbours, and again when a colour space converts it.
	costSample = 32
	// costCrossing is a segment of a path crossing a row of pixels, which finds
	// where it cuts the row and sorts it among the others.
	costCrossing = 128
)

// work counts what one render has done, shared with the renderers of its pattern
// cells and soft masks, so a stream that paints others any number of times is
// charged for each painting. The operators and the glyphs check it
// ([renderer.run], [renderer.showString]): what one of them paints is bounded by
// the render pixel budget.
type work struct {
	operators    int64 // run so far, for [opsPerContextCheck]
	spent, limit int64 // in parts of an operator
}

// newWork returns the work of a render of a pixel budget, that of the given
// operators. A caller that raises [models.Limits.MaxRenderPixels] for pages of
// more pixels gets as much more work to paint them.
func newWork(operators, budget int64) *work {
	limit := costOperator * operators
	return &work{limit: max(limit, limit/limits.DefaultMaxRenderPixels*budget)}
}

// step counts an operator or a glyph, and returns the error that ends the render
// once its work passes the limit.
func (w *work) step() error {
	w.spent += costOperator
	if w.spent > w.limit {
		return limits.Raisable("MaxRenderPixels", fmt.Errorf("%w, more than that of %d operators, what they paint counted by its pixels", ErrTooMuchWork, w.limit/costOperator))
	}
	return nil
}

// pixels counts n pixels at cost each.
func (w *work) pixels(n, cost int64) { w.spent += n * cost }

// painted counts, at cost each, the pixels an element paints, those of alpha
// above zero: one value in every stride of alpha.
func (w *work) painted(alpha []float32, stride int, cost int64) {
	var n, i int
	// Four values a turn: the running count then waits on one addition for
	// the four of them, not on one for each.
	for ; i < len(alpha)-3*stride; i += 4 * stride {
		n += covered(alpha[i]) + covered(alpha[i+stride]) + covered(alpha[i+2*stride]) + covered(alpha[i+3*stride])
	}
	for ; i < len(alpha); i += stride {
		n += covered(alpha[i])
	}
	w.pixels(int64(n), cost)
}

// covered returns 1 for an alpha above zero, 0 for any other value, NaN
// included.
func covered(alpha float32) int {
	if alpha > 0 {
		return 1
	}
	return 0
}

// crossings returns how many rows of a raster of the given height the segments of
// p cross, one at least each, a curve taken along its control points.
func crossings(p geom.Path, height int) int64 {
	n, last := int64(len(p.Pts)), 0.0
	for i, pt := range p.Pts {
		y := max(0, min(pt.Y, float64(height)))
		if d := math.Abs(y - last); i > 0 && d > 0 { // false for a NaN
			n += int64(d)
		}
		last = y
	}
	return n
}

// pixelsOf returns how many pixels b holds.
func pixelsOf(b image.Rectangle) int64 { return int64(b.Dx()) * int64(b.Dy()) }
