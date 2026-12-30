package raster

import (
	"cmp"
	"context"
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// sampleScale is how many cells a pixel spans along each axis in the grid
// [Shape.SampleIn] tests: the 4 by 4 grid poppler's Splash anti-aliases on
// (splashAASize). A pixel is tested at the cell at its top-left corner.
const sampleScale = 4

// sampleSeg is one segment of a shape in sample cells, oriented top to
// bottom: (x0, y0) is its top end. dir is +1 or -1 by the way the path walks
// it.
type sampleSeg struct {
	x0, y0, x1, y1 float64
	dir            int
}

// sampleSpan is the run of cells, x0 to x1 inclusive, a segment crosses on
// one row of cells, and the winding it adds to the cells right of the run.
type sampleSpan struct {
	x0, x1 int
	count  int
}

// SampleIn returns, over box, a part of the raster, row by row, 1 where the
// shape reaches the pixel's sample cell and 0 elsewhere. The sample cell is
// the top-left quarter by quarter of a pixel, the first cell of the 4 by 4
// grid poppler anti-aliases on: a pixel is in when a segment of the shape
// crosses that cell, or when the cell's top-left corner lies inside under
// the fill rule, its winding counted over the segments that cross the
// cell row's top edge left of the cell.
//
// This is poppler's reading of a clipping path where it paints whole
// pixels, a glyph bitmap or a transparency group's result
// (SplashClip::test over SplashXPathScanner), not a spec rule: ISO
// 32000-1, 8.5.4 makes the clipping path an exact region and leaves its
// rasterisation to the renderer.
//
// The segments are sorted on the first call; each call then costs a pass
// over them, plus, on each of box's rows, the segments that cross it, plus
// box's pixels. The first call on a shape that is not [Shape.Held] reads its
// path for the whole raster, and the others copy. It fails with the error of
// ctx once it is done. It is safe for concurrent use, as the Shape is.
func (s *Shape) SampleIn(ctx context.Context, box image.Rectangle) ([]float32, error) {
	box = box.Intersect(image.Rect(0, 0, s.width, s.height))
	out := make([]float32, box.Dx()*box.Dy()) // fits int: box cut to the raster, w*h <= MaxRenderPixels (page group allocated)
	if box.Empty() {
		return out, nil
	}
	w := box.Dx()
	if !s.Held() {
		marks, err := s.sampleMarks(ctx)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if marks[(box.Min.Y+i/w)*s.width+box.Min.X+i%w] {
				out[i] = 1
			}
		}
		return out, nil
	}
	s.samplesOnce.Do(func() { s.samples = s.sampleSegs() })
	segs := s.samples
	if len(segs) == 0 {
		return out, nil
	}
	// A glyph's box is narrow: its counts stay on the stack.
	var narrow [64]int
	counts := narrow[:]
	if 2*(w+1) > len(narrow) {
		counts = make([]int, 2*(w+1)) // fits int: out holds a row of w values
	}
	line := sampleLine{x: box.Min.X, count: counts[:w+1], touched: counts[w+1:][:w+1]}
	// Few segments cross a row of most clips: they stay on the stack.
	var few [8]sampleSeg
	active := few[:0]
	next, work := 0, 0
	for y := box.Min.Y; y < box.Max.Y; y++ {
		row := float64(y * sampleScale)
		kept := active[:0]
		for _, sg := range active {
			if math.Floor(sg.y1) >= row {
				kept = append(kept, sg)
			}
		}
		active = kept
		for next < len(segs) && math.Floor(segs[next].y0) <= row {
			if math.Floor(segs[next].y1) >= row {
				active = append(active, segs[next])
			}
			next++
		}
		if len(active) == 0 {
			continue
		}
		if work += len(active); work > scanWorkPerContextCheck {
			work = 0
			if err := ctx.Err(); err != nil {
				return nil, fmt.Errorf("sampling a path: %w", err)
			}
		}
		for _, sg := range active {
			line.add(sg.span(row))
		}
		values := out[(y-box.Min.Y)*w:][:w]
		line.read(s.rule, func(x int) { values[x] = 1 })
	}
	return out, nil
}

// sampleLine gathers the spans of one row of pixels, x the first of them. Both
// slices hold a value per pixel and one more: count[i] adds the winding of the
// spans that end left of pixel x+i, and touched[i] how many spans begin to cover
// sample cells there, less those that end before it.
type sampleLine struct {
	x              int
	count, touched []int
}

func (l *sampleLine) add(sp sampleSpan) {
	w := len(l.count) - 1
	// The columns whose sample cell, at x*sampleScale, the span covers.
	lo := max(ceilDiv(sp.x0, sampleScale)-l.x, 0)
	past := min(floorDiv(sp.x1, sampleScale)-l.x+1, w)
	if lo < past {
		l.touched[lo]++
		l.touched[past]--
	}
	// The columns past the span see its winding.
	l.count[max(past, 0)] += sp.count
}

// read calls in with each pixel, counted from x, the spans added put inside
// under rule, and clears the line.
func (l *sampleLine) read(rule FillRule, in func(x int)) {
	winding, touched := 0, 0
	for x := range len(l.count) - 1 {
		winding += l.count[x]
		touched += l.touched[x]
		if touched > 0 || inside(rule, winding) {
			in(x)
		}
	}
	clear(l.count)
	clear(l.touched)
}

// sampleStripCells is how many pixels of a raster [Shape.sampleMarks] gathers
// spans for at a time, 16 bytes each.
const sampleStripCells = 1 << 20

// sampleMarks returns, for each pixel of the raster, whether [Shape.SampleIn]
// gives it 1, for a shape that is not held flattened.
func (s *Shape) sampleMarks(ctx context.Context) ([]bool, error) {
	s.marksMu.Lock()
	defer s.marksMu.Unlock()
	if s.marks != nil {
		return s.marks, nil
	}
	marks := make([]bool, s.width*s.height) // fits int: the raster, w*h <= MaxRenderPixels (page group allocated)
	per := s.width + 1
	rows := min(max(sampleStripCells/per, 1), s.height)
	counts := make([]int, 2*per*rows) // fits int: at most twice the raster and a column, or sampleStripCells
	lines := make([]sampleLine, rows)
	for i := range lines {
		at := counts[2*per*i:] // fits int: within counts
		lines[i] = sampleLine{count: at[:per], touched: at[per:][:per]}
	}
	stream := pathStream(s.path)
	for y0 := 0; y0 < s.height; y0 += rows {
		last := min(y0+rows, s.height) - 1
		// A sample cell on the edge of the view takes a segment that only
		// touches it: the view is a pixel wider.
		err := stream.Read(ctx, rasterRect(-1, y0-1, s.width+1, last+1), func(pts []geom.Point) {
			for i := 1; i < len(pts); i++ {
				sg := newSampleSeg(pts[i-1], pts[i])
				from := max(ceilDiv(cellOf(sg.y0), sampleScale), y0)
				for y := from; y <= min(floorDiv(cellOf(sg.y1), sampleScale), last); y++ {
					lines[y-y0].add(sg.span(float64(y * sampleScale)))
				}
			}
		})
		if err != nil {
			return nil, err
		}
		for y := y0; y <= last; y++ {
			values := marks[y*s.width:][:s.width]
			lines[y-y0].read(s.rule, func(x int) { values[x] = true })
		}
	}
	s.marks = marks
	return marks, nil
}

// span returns the cells sg crosses on the row of cells starting at row,
// and the winding it adds right of them: its direction when it crosses the
// row's top edge, nothing when it starts on the row.
func (sg sampleSeg) span(row float64) sampleSpan {
	var xa, xb float64
	if math.Floor(sg.y0) == math.Floor(sg.y1) {
		xa, xb = sg.x0, sg.x1
	} else {
		lo, hi := min(sg.x0, sg.x1), max(sg.x0, sg.x1)
		at := func(y float64) float64 {
			return min(max(sg.x0+(y-sg.y0)*(sg.x1-sg.x0)/(sg.y1-sg.y0), lo), hi)
		}
		xa = sg.x0
		if row > sg.y0 {
			xa = at(row)
		}
		xb = at(row + 1)
	}
	sp := sampleSpan{x0: cellOf(min(xa, xb)), x1: cellOf(max(xa, xb))}
	if sg.y0 < row {
		sp.count = sg.dir
	}
	return sp
}

// cellOf returns the cell holding x, clamped far outside any raster to a
// bound an int holds on 32 and 64 bits, so the conversion cannot overflow.
func cellOf(x float64) int {
	const limit = min(1<<40, math.MaxInt/2)
	return int(min(max(math.Floor(x), -limit), limit))
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

func ceilDiv(a, b int) int {
	return -floorDiv(-a, b)
}

// newSampleSeg returns the segment from a to b, in device space.
func newSampleSeg(a, b geom.Point) sampleSeg {
	if a.Y > b.Y {
		return sampleSeg{x0: b.X * sampleScale, y0: b.Y * sampleScale, x1: a.X * sampleScale, y1: a.Y * sampleScale, dir: -1}
	}
	return sampleSeg{x0: a.X * sampleScale, y0: a.Y * sampleScale, x1: b.X * sampleScale, y1: b.Y * sampleScale, dir: 1}
}

// sampleSegs returns the shape's segments in sample cells, sorted by their
// top.
func (s *Shape) sampleSegs() []sampleSeg {
	var segs []sampleSeg
	for _, pl := range s.polys {
		n := len(pl.Pts)
		if n < 2 {
			continue
		}
		for i, a := range pl.Pts {
			segs = append(segs, newSampleSeg(a, pl.Pts[(i+1)%n]))
		}
	}
	slices.SortFunc(segs, func(p, q sampleSeg) int { return cmp.Compare(p.y0, q.y0) })
	return segs
}
