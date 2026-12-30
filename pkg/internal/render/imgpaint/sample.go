package imgpaint

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// maxBoxTaps is the footprint, in samples per axis, past which an image is
// first averaged into boxes of whole samples ([boxSide]), the grid its pixels
// then filter. It bounds the work of a pixel, whose footprint of up to
// maxBoxTaps samples overlaps at most maxBoxTaps+1 of them, to (maxBoxTaps+1)²
// reads whatever image a file draws into it. Up to 8:1 every sample is weighed
// by the share of the footprint it covers; past that each box is, and it is an
// eighth to a quarter of the footprint wide.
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
// the extent, in samples, one device pixel's footprint covers on each axis. A
// sample is a box of kx × ky samples of the image. The unit square is sx × sy
// samples, less than w × h where the last box is not full.
type grid struct {
	w, h        int
	kx, ky      int
	sx, sy      float64
	ex, ey      float64
	interpolate bool
}

// newGrid lays the grid of an image of w × h samples over the unit square whose
// device-to-unit Jacobian has extents eux and euy (unit-square units per device
// pixel).
func newGrid(w, h int, eux, euy float64, interpolate bool) grid {
	g := grid{interpolate: interpolate}
	g.w, g.kx, g.sx, g.ex = boxes(w, eux)
	g.h, g.ky, g.sy, g.ey = boxes(h, euy)
	return g
}

// boxes returns how many boxes an axis of size samples makes, the samples of
// each ([boxSide]), and the axis and a device pixel's footprint in boxes.
func boxes(size int, extent float64) (n, k int, scale, footprint float64) {
	scale, footprint = float64(size), extent*float64(size)
	if k = boxSide(footprint, size); k == 1 {
		return size, 1, scale, min(footprint, maxBoxTaps)
	}
	// A footprint past the whole axis takes in all of it.
	return (size-1)/k + 1, k, scale / float64(k), min(footprint/float64(k), maxBoxTaps)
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
			if acrossImage(u, float64(math.Abs(inv[0])*edgeTolerance)) {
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

// edgeTolerance is how far, in device pixels, the edge of an image may lie from a
// pixel center and still count as on it. The rounding of a matrix moves an edge
// by far less, so an image whose edge falls on a center paints the same pixels
// however its position was reached, a glyph after a TJ number and one after the
// glyphs the number stands for alike.
const edgeTolerance = 1e-6

// Image space covers [0, w) × [0, h) samples, so the unit square is half open:
// acrossImage holds u to [0, 1) and downImage holds v to (0, 1], both edges moved
// by tol, [edgeTolerance] in the units of the square. Neither holds a NaN.
func acrossImage(u, tol float64) bool { return u >= -tol && u < 1-tol }

func downImage(v, tol float64) bool { return v > tol && v <= 1+tol }

// taps fills xt and yt with the taps of the device pixel whose centre maps to
// (u, v) in the unit square. Image space puts sample row 0 at the top of the
// square (ISO 32000-1, 8.9.4), hence the flip on v.
func (g *grid) taps(u, v float64, xt, yt *axisTaps) {
	g.column(u, xt)
	g.row(v, yt)
}

// column fills xt with the taps along the width at u.
func (g *grid) column(u float64, xt *axisTaps) {
	axis(u*g.sx, g.ex, g.w, g.interpolate, xt)
}

// row fills yt with the taps along the height at v.
func (g *grid) row(v float64, yt *axisTaps) {
	axis((1-v)*g.sy, g.ey, g.h, g.interpolate, yt)
}

// axis fills out with the taps at sample coordinate s for a footprint of
// extent samples on an axis of size samples. See the package documentation
// for the choice of filter.
func axis(s, extent float64, size int, interpolate bool, out *axisTaps) {
	switch {
	case extent > 1+footprintSlack:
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
