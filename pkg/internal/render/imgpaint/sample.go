package imgpaint

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// maxBoxTaps caps the footprint, in samples per axis, the box filter
// averages exactly. Not spec-mandated: it bounds the work of drawing a huge
// image into a few pixels, which a file controls, to (maxBoxTaps+1)² reads per
// pixel, since a footprint of up to maxBoxTaps samples overlaps at most
// maxBoxTaps+1 of them. Up to 8:1 every sample is weighed by the share of the
// footprint it covers; a larger reduction reads maxBoxTaps evenly spaced
// samples, which keeps its residual aliasing below what one 8-bit level shows
// on photographic content.
const maxBoxTaps = 8

// footprintSlack is how far past a whole number of samples a pixel's
// footprint may run before it counts one more. Page matrices rarely land on
// exact ratios: a 150 dpi page shows a 150 ppi image at a footprint of
// 1.0000001, and an 8-sample image placed at 7.99 points at 72 dpi at 1.0013.
// Counting the sliver as a whole extra tap would weigh a neighbour as much as
// the sample itself and blur an image drawn at its own resolution. One
// percent is far below a visible change of scale and far above float error.
const footprintSlack = 0.01

// tap is one sample index on an axis and its weight.
type tap struct {
	i int
	w float32
}

// axisTaps holds the taps of one axis for one device pixel.
type axisTaps struct {
	n int
	t [maxBoxTaps + 1]tap
}

// grid is a sample grid laid over the unit square: size samples per axis and
// the extent, in samples, one device pixel's footprint covers on each axis.
type grid struct {
	w, h        int
	ex, ey      float64
	interpolate bool
}

// newGrid lays a w × h grid over the unit square whose device-to-unit
// Jacobian has extents eux and euy (unit-square units per device pixel).
func newGrid(w, h int, eux, euy float64, interpolate bool) grid {
	return grid{w: w, h: h, ex: eux * float64(w), ey: euy * float64(h), interpolate: interpolate}
}

// minTabledPixels is how many device pixels an upright drawing covers before
// its column taps are tabled: a page holds thousands of smaller images, on
// which the table's allocations cost as much as the taps it saves, or more.
const minTabledPixels = 256

// maxTabledColumns is the widest drawing whose column taps are tabled. Anti-DoS
// guard, not spec-mandated: a table takes up to 152 bytes a column for each of
// at most three grids, which on a raster a few rows high and millions of pixels
// wide, a shape the file chooses, would pass the raster itself. 16384 columns
// are a page 54 inches wide at 300 dpi, and their table 7.5 MB at most. A wider
// drawing finds the taps of each pixel, and paints the same.
const maxTabledColumns = 1 << 14

// colTaps holds the taps along the width of an upright drawing, for the
// image's grid and then each separate mask's. The taps of column col of grid i
// are t[off[i*n+col]:off[i*n+col+1]], with n columns a grid. down is room for
// the taps along the height of each separate mask at the current row.
type colTaps struct {
	n    int
	t    []tap
	off  []int
	down []axisTaps
}

// tableColumns tables the taps of the n columns from device column left, for a
// drawing whose first device row is top.
//
// Upright means inv[1] and inv[2] are zero. [unitPoint] still adds the term of
// the other axis to u and to v, that zero times the pixel's centre. The centre
// is an integer plus a half and an inverse [geom.Matrix.Invert] returns is
// finite, so the term is a zero, never a NaN. Adding a zero changes nothing but
// perhaps the sign of a zero sum, and no tap or bound depends on that sign. So
// the u of a column at one row is its u at every row, and the v of a row at one
// column is its v at every column.
func tableColumns(inv geom.Matrix, left, n, top int, img *grid, sep []grid) colTaps {
	c := colTaps{n: n, off: make([]int, 1, (1+len(sep))*n+1), down: make([]axisTaps, len(sep))} // fits int: at most 3 grids of maxTabledColumns
	// Room for the most taps each grid gives a column. It fits int: at most
	// maxTabledColumns columns of maxBoxTaps+1 taps, for three grids.
	room := func(g *grid) int { return n * (numeric.ClampInt(g.ex, 0, maxBoxTaps-1) + 2) }
	size := room(img)
	for k := range sep {
		size += room(&sep[k])
	}
	c.t = make([]tap, 0, size)
	cy := float64(top) + 0.5
	var xt axisTaps
	for i := range 1 + len(sep) {
		g := img
		if i > 0 {
			g = &sep[i-1]
		}
		for col := range n {
			u, _ := unitPoint(inv, float64(left+col)+0.5, cy)
			if acrossImage(u) {
				g.column(u, &xt)
				c.t = append(c.t, xt.t[:xt.n]...)
			}
			c.off = append(c.off, len(c.t))
		}
	}
	return c
}

// at returns the taps of column col of grid i.
func (c *colTaps) at(i, col int) []tap {
	k := i*c.n + col // fits int: an index of off
	return c.t[c.off[k]:c.off[k+1]]
}

// unitPoint maps the device point (cx, cy) through inv to the unit square.
func unitPoint(inv geom.Matrix, cx, cy float64) (u, v float64) {
	return float64(inv[0]*cx) + float64(inv[2]*cy) + inv[4], float64(inv[1]*cx) + float64(inv[3]*cy) + inv[5]
}

// Image space covers [0, w) × [0, h) samples, so the unit square is half open:
// acrossImage holds u to [0, 1) and downImage holds v to (0, 1]. Neither holds
// a NaN.
func acrossImage(u float64) bool { return u >= 0 && u < 1 }

func downImage(v float64) bool { return v > 0 && v <= 1 }

// taps fills xt and yt with the taps of the device pixel whose centre maps to
// (u, v) in the unit square. Image space puts sample row 0 at the top of the
// square (ISO 32000-1, 8.9.4), hence the flip on v.
func (g *grid) taps(u, v float64, xt, yt *axisTaps) {
	g.column(u, xt)
	g.row(v, yt)
}

// column fills xt with the taps along the width at u.
func (g *grid) column(u float64, xt *axisTaps) {
	axis(u*float64(g.w), g.ex, g.w, g.interpolate, xt)
}

// row fills yt with the taps along the height at v.
func (g *grid) row(v float64, yt *axisTaps) {
	axis((1-v)*float64(g.h), g.ey, g.h, g.interpolate, yt)
}

// axis fills out with the taps at sample coordinate s for a footprint of
// extent samples on an axis of size samples. See the package documentation
// for the choice of filter.
func axis(s, extent float64, size int, interpolate bool, out *axisTaps) {
	switch {
	case extent > 1+footprintSlack && extent <= maxBoxTaps:
		// A box filter weighs each sample by the length of the footprint it
		// covers: a footprint of 10/9 sample lies mostly over one sample and
		// takes a ninth of the next, rather than half of each.
		lo, hi := s-float64(extent/2), s+float64(extent/2)
		n := 0
		for i := math.Floor(lo); i < hi && n < len(out.t); i++ {
			cover := min(hi, i+1) - max(lo, i)
			if cover <= 0 {
				continue
			}
			out.t[n] = tap{i: clampIndex(i, size), w: float32(cover / extent)}
			n++
		}
		out.n = n
	case extent > maxBoxTaps:
		n := maxBoxTaps
		w := 1 / float32(n)
		step := extent / float64(n)
		start := s - float64(extent/2) + float64(step/2)
		for k := range n {
			out.t[k] = tap{i: clampIndex(math.Floor(start+float64(float64(k)*step)), size), w: w}
		}
		out.n = n
	case interpolate:
		f := s - 0.5
		i0 := math.Floor(f)
		t := float32(f - i0)
		out.t[0] = tap{i: clampIndex(i0, size), w: 1 - t}
		out.t[1] = tap{i: clampIndex(i0+1, size), w: t}
		out.n = 2
	default:
		out.t[0] = tap{i: clampIndex(math.Floor(s), size), w: 1}
		out.n = 1
	}
}

// clampIndex returns f as a sample index inside [0, size), so a tap past an
// edge reads the edge sample.
func clampIndex(f float64, size int) int {
	switch {
	case !numeric.NonNegative(f):
		return 0
	case f >= float64(size-1):
		return size - 1
	}
	return int(f)
}
