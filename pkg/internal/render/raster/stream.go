package raster

import (
	"context"
	"fmt"
	"image"
	"math"
	"slices"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// stripEdges is how many edges [scanStream] makes room for at least: 10 MB.
const stripEdges = 1 << 18

// edgeBytes is how many bytes a held edge takes.
const edgeBytes = int64(unsafe.Sizeof(edge{}))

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
	// heights holds what each row is cut at should it be crowded.
	heights []rowHeights
}

// countRows reads s once over a raster of width × height pixels.
func countRows(ctx context.Context, s Stream, width, height int) (rowCounts, error) {
	// fits int: a caller holds the raster, of 4 bytes a pixel or more, under its pixel budget
	c := rowCounts{starts: make([]int, height), active: make([]int, height+1), heights: make([]rowHeights, height)}
	view := rasterRect(0, 0, width, height)
	bounds := noEdges
	err := s.edges(ctx, view, view, func(e *edge) {
		bounds = withEdge(bounds, e)
		first, end := e.rows()
		c.starts[first]++
		c.active[first]++
		c.active[end]--
		c.heights[first].add(e, float64(first))
		if last := end - 1; last > first {
			c.heights[last].add(e, float64(last))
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

// edges reads the part of s inside box and calls use with each edge of it that
// reaches the rows of box, cut to view, the whole raster. The edge is use's until it
// returns.
func (s Stream) edges(ctx context.Context, box, view geom.Rect, use func(*edge)) error {
	var buf [4]edge
	return s.Read(ctx, box, func(pts []geom.Point) {
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			if max(a.Y, b.Y) <= box.Min.Y || min(a.Y, b.Y) >= box.Max.Y {
				continue
			}
			clipped := clipEdge(buf[:0], a, b, view)
			for i := range clipped {
				use(&clipped[i])
			}
		}
	})
}

// rasterRect is the rectangle of the pixels x0 to x1 and y0 to y1.
func rasterRect(x0, y0, x1, y1 int) geom.Rect {
	return geom.Rect{Min: geom.Point{X: float64(x0), Y: float64(y0)}, Max: geom.Point{X: float64(x1), Y: float64(y1)}}
}

// rows returns the first row e reaches and the one past the last.
func (e *edge) rows() (first, end int) {
	return int(math.Floor(e.y0)), int(math.Ceil(e.y1))
}

// strips divides the rows of a stream into those one reading takes in.
type strips struct {
	rowCounts

	// room is how many bytes a strip of more than one row takes at most, and
	// bandBytes how many a band of a crowded row does.
	room, bandBytes int64
	// counted marks the rows of the strip whose edges are counted as they are
	// read, and not held, and cuts holds the boundaries of their bands, row after
	// row.
	counted []bool
	cuts    []float64
}

// next returns the end of the strip from row y0 on, and how many edges it holds at
// most. A crowded row counts its edges where that takes less memory than they do.
func (s *strips) next(y0 int) (y1, held int) {
	s.cuts = s.cuts[:0]
	var used int64
	for y1 = y0; y1 < s.box.Max.Y; y1++ {
		// The edges that go on from a row that holds them are held.
		more, first := s.active[y1], len(s.cuts)
		if y1 > y0 && !s.counted[y1-1] {
			more = s.starts[y1]
		}
		bytes := int64(more) * edgeBytes
		s.counted[y1] = false
		if isCrowded(s.active[y1], s.box.Dx()) {
			s.cuts = s.heights[y1].cuts(s.cuts, float64(y1))
			if row := int64(len(s.cuts)-first-1) * s.bandBytes; row < bytes {
				more, bytes, s.counted[y1] = 0, row, true
			}
		}
		full := y1 > y0 && used+bytes > s.room
		if full || !s.counted[y1] {
			s.cuts = s.cuts[:first]
		}
		if full {
			break
		}
		used += bytes
		held += more
	}
	return y1, held
}

// scanStream converts s into coverage as [scan] converts edges, a strip of rows
// at a time. in returns where the box of the path is written, and its stride;
// it is not called for a path without coverage.
//
// The strips are as tall as their memory allows: that of as many edges as the
// path has steps, that of [stripEdges], or a value a pixel of the raster, a share
// of what a caller holds. The edges of a crowded row ([maxSortedEdges]) are
// counted and not held when they are many for its pixels. Where its bands take
// more than a strip may, the path is read again for each few of them: a row
// takes no more memory than its pixels need, however many lines and curves
// cross it.
func scanStream(ctx context.Context, s Stream, rule FillRule, width, height int, clip *surface.Mask, in func(image.Rectangle) ([]float32, int)) error {
	c, err := countRows(ctx, s, width, height)
	if err != nil || c.box.Empty() {
		return err
	}
	dst, stride := in(c.box)
	view := rasterRect(0, 0, width, height)
	x0, top, boxWidth := c.box.Min.X, c.box.Min.Y, c.box.Dx()
	strip := strips{
		rowCounts: c,
		room:      max(int64(max(stripEdges, s.Steps))*edgeBytes, 4*int64(width)*int64(height)),
		bandBytes: crowdedBytes * int64(boxWidth),
		counted:   make([]bool, height), // fits int: a row of the raster, as in countRows
	}
	rows := make([]crowdedRow, height) // fits int: as counted
	bands := new(crowdedRow)
	var edges []edge
	sums := make([]float64, 2*boxWidth+1) // fits int: dst holds a row of boxWidth values
	acc, diff := sums[:boxWidth], sums[boxWidth:]
	for y0, y1 := top, 0; y0 < c.box.Max.Y; y0 = y1 {
		var held int
		y1, held = strip.next(y0)
		most := len(strip.cuts)
		if y1 == y0+1 {
			most = int(min(int64(most), max(strip.room/strip.bandBytes, subBands))) // fits int: at most len(strip.cuts)
		}
		if len(bands.used) < most*boxWidth { // fits int: a byte of each is within strip.room or a row
			bands = newCrowdedRow(boxWidth, most)
		}
		if y1 == y0+1 && strip.counted[y0] {
			for bands.cuts = range bandParts(strip.cuts, most) {
				if err := s.edges(ctx, rasterRect(0, y0, width, y1), view, func(e *edge) { bands.add(e, x0) }); err != nil {
					return err
				}
				bands.read(rule, acc)
			}
			writeRow(dst[(y0-top)*stride:][:boxWidth], acc, diff, x0, y0, clip) // fits int: a row of dst
			continue
		}
		for y, first := y0, 0; y < y1; y++ {
			if strip.counted[y] {
				end := first + slices.Index(strip.cuts[first:], float64(y+1)) + 1
				rows[y] = bands.part(first, strip.cuts[first:end])
				first = end
			}
		}
		if cap(edges) < held {
			edges = make([]edge, 0, held)
		}
		edges = edges[:0]
		err := s.edges(ctx, rasterRect(0, y0, width, y1), view, func(e *edge) {
			first, end := e.rows()
			hold := false
			for y := max(first, y0); y < min(end, y1); y++ {
				if strip.counted[y] {
					rows[y].add(e, x0)
				} else {
					hold = true
				}
			}
			if hold {
				edges = append(edges, *e)
			}
		})
		if err != nil {
			return err
		}
		if err := scan(ctx, edges, c.box, y0, y1, strip.counted, rule, clip, dst, stride); err != nil {
			return err
		}
		for y := y0; y < y1; y++ {
			if strip.counted[y] {
				rows[y].read(rule, acc)
				writeRow(dst[(y-top)*stride:][:boxWidth], acc, diff, x0, y, clip) // fits int: a row of dst
			}
		}
	}
	return nil
}
