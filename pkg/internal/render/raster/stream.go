package raster

import (
	"context"
	"fmt"
	"image"
	"math"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// stripEdges is how many edges [scanStream] makes room for at least: 10 MB.
const stripEdges = 1 << 18

// Stream is a path that costs too much to hold flattened. The scan reads it
// again for each strip of rows of the raster.
type Stream struct {
	// Steps is how many steps the path the stream comes from holds. The scan
	// holds edges in proportion.
	Steps int
	// Read gives emit the line segments of the path in device space, as runs of
	// points joined from one to the next, in any order and as often as the path
	// draws them. Together the runs close every subpath. Segments wholly above,
	// below, left or right of view may be replaced by others with the same ends
	// there, or left out with the rest of their subpath. emit does not keep the
	// points. Read fails with the error of ctx once it is
	// done.
	Read func(ctx context.Context, view geom.Rect, emit func([]geom.Point)) error
}

// pathStream is the stream of a path to fill, in device space.
func pathStream(p geom.Path) Stream {
	return Stream{Steps: len(p.Ops), Read: func(ctx context.Context, view geom.Rect, emit func([]geom.Point)) error {
		f := flattener{tol: FillTolerance, cull: &view, curve: streamCurveSegments, emit: emit}
		if err := f.run(ctx, p); err != nil {
			return fmt.Errorf("flattening the path: %w", err)
		}
		return nil
	}}
}

// FillStream computes the coverage of s as [Fill] computes a path's.
func FillStream(ctx context.Context, s Stream, rule FillRule, width, height int, clip *surface.Mask) (*Coverage, error) {
	if err := checkFill(rule, width, height, clip); err != nil {
		return nil, err
	}
	cov := &Coverage{}
	err := scanStream(ctx, s, rule, width, height, clip, func(box image.Rectangle) ([]float32, int) {
		*cov = Coverage{X: box.Min.X, Y: box.Min.Y, Width: box.Dx(), Height: box.Dy()}
		cov.A = make([]float32, cov.Width*cov.Height) // fits int: edges clipped to the raster: <= w*h <= MaxRenderPixels (page group)
		return cov.A, cov.Width
	})
	if err != nil {
		return nil, err
	}
	return cov, nil
}

// rowCounts is what one reading of a stream says of the edges it makes.
type rowCounts struct {
	// box is their [edgeBounds], empty without an edge.
	box image.Rectangle
	// starts and active are, by row of the raster, how many edges start on it
	// and how many reach it.
	starts, active []int
}

// countRows reads s once over a raster of width × height pixels.
func countRows(ctx context.Context, s Stream, width, height int) (rowCounts, error) {
	// fits int: a caller holds the raster, of 4 bytes a pixel or more, under its pixel budget
	c := rowCounts{starts: make([]int, height), active: make([]int, height+1)}
	view := rasterRect(0, 0, width, height)
	bounds := noEdges
	err := s.Read(ctx, view, func(pts []geom.Point) {
		var buf [4]edge
		for i := 1; i < len(pts); i++ {
			edges := clipEdge(buf[:0], pts[i-1], pts[i], view)
			for i := range edges {
				bounds = withEdge(bounds, &edges[i])
				first, end := edges[i].rows()
				c.starts[first]++
				c.active[first]++
				c.active[end]--
			}
		}
	})
	if err != nil {
		return rowCounts{}, err
	}
	if bounds.Min.Y <= bounds.Max.Y {
		c.box = pixelBounds(bounds)
	}
	for y := 1; y < height; y++ {
		c.active[y] += c.active[y-1]
	}
	return c, nil
}

// rasterRect is the rectangle of the pixels x0 to x1 and y0 to y1.
func rasterRect(x0, y0, x1, y1 int) geom.Rect {
	return geom.Rect{Min: geom.Point{X: float64(x0), Y: float64(y0)}, Max: geom.Point{X: float64(x1), Y: float64(y1)}}
}

// rows returns the first row e reaches and the one past the last.
func (e *edge) rows() (first, end int) {
	return int(math.Floor(e.y0)), int(math.Ceil(e.y1))
}

// scanStream converts s into coverage as [scan] converts edges, a strip of rows
// at a time. in returns where the box of the path is written, and its stride;
// it is not called for a path without coverage.
//
// The strips are as tall as their memory allows: that of as many edges as the
// path has steps, that of [stripEdges], or a value a pixel of the raster, a share
// of what a caller holds. The edges of a crowded row ([maxSortedEdges]) are
// counted and not held, so a row takes no more memory than its pixels need,
// however many lines and curves cross it.
func scanStream(ctx context.Context, s Stream, rule FillRule, width, height int, clip *surface.Mask, in func(image.Rectangle) ([]float32, int)) error {
	c, err := countRows(ctx, s, width, height)
	if err != nil || c.box.Empty() {
		return err
	}
	const edgeBytes = int(unsafe.Sizeof(edge{}))
	dst, stride := in(c.box)
	crowded := make([]bool, height) // fits int: a row of the raster, as in countRows
	for y := range crowded {
		crowded[y] = c.active[y] > maxSortedEdges
	}
	view := rasterRect(0, 0, width, height)
	boxWidth := c.box.Dx()
	room := max(max(stripEdges, s.Steps)*edgeBytes, 4*width*height) // fits int: less than the path and the raster the caller holds
	counts := make([]*crowdedRow, height)                           // fits int: as crowded
	var free []*crowdedRow
	var edges []edge
	sums := make([]float64, 2*boxWidth+1) // fits int: dst holds a row of boxWidth values
	acc, diff := sums[:boxWidth], sums[boxWidth:]
	for y0 := c.box.Min.Y; y0 < c.box.Max.Y; {
		y1, n, used := y0, 0, 0
		for y1 < c.box.Max.Y {
			more, bytes := 0, crowdedBytes*boxWidth
			if !crowded[y1] {
				// The edges that go on from a row that holds them are held.
				if more = c.active[y1]; y1 > y0 && !crowded[y1-1] {
					more = c.starts[y1]
				}
				bytes = more * edgeBytes
			}
			if y1 > y0 && used+bytes > room {
				break
			}
			used += bytes
			n += more
			if crowded[y1] {
				if len(free) == 0 {
					free = append(free, newCrowdedRow(boxWidth))
				}
				counts[y1], free = free[len(free)-1], free[:len(free)-1]
			}
			y1++
		}
		edges = edges[:0]
		if cap(edges) < n {
			edges = make([]edge, 0, n)
		}
		err := s.Read(ctx, rasterRect(0, y0, width, y1), func(pts []geom.Point) {
			var buf [4]edge
			for i := 1; i < len(pts); i++ {
				a, b := pts[i-1], pts[i]
				if max(a.Y, b.Y) <= float64(y0) || min(a.Y, b.Y) >= float64(y1) {
					continue
				}
				clipped := clipEdge(buf[:0], a, b, view)
				for i := range clipped {
					e := &clipped[i]
					first, end := e.rows()
					hold := false
					for y := max(first, y0); y < min(end, y1); y++ {
						if crowded[y] {
							counts[y].add(e, c.box.Min.X, float64(y))
						} else {
							hold = true
						}
					}
					if hold {
						edges = append(edges, *e)
					}
				}
			}
		})
		if err != nil {
			return err
		}
		if err := scan(ctx, edges, c.box, y0, y1, crowded, rule, clip, dst, stride); err != nil {
			return err
		}
		for y := y0; y < y1; y++ {
			if crowded[y] {
				counts[y].read(rule, acc)
				writeRow(dst[(y-c.box.Min.Y)*stride:][:boxWidth], acc, diff, c.box.Min.X, y, clip)
				free = append(free, counts[y])
				counts[y] = nil
			}
		}
		y0 = y1
	}
	return nil
}
