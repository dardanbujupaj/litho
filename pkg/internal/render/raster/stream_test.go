package raster

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// denseStar is a star of n sides around (cx, cy), its corners on circles of
// radius r and r/2 in turn: it encloses close to πr²/2.
func denseStar(cx, cy, r float64, n int) geom.Path {
	var p geom.Path
	for i := range n {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		at := r / float64(1+i%2)
		if q := pt(cx+at*cos, cy+at*sin); i == 0 {
			p.MoveTo(q)
		} else {
			p.LineTo(q)
		}
	}
	p.Close()
	return p
}

// curls is n curves back and forth across the raster, each of more than a
// hundred chords, that lie in its rows y to y+1.
func curls(w, y float64, n int) geom.Path {
	var p geom.Path
	p.MoveTo(pt(0, y))
	for range n {
		p.CubicTo(pt(4*w, y+0.1), pt(-3*w, y+0.9), pt(w, y+1))
		p.CubicTo(pt(-3*w, y+0.9), pt(4*w, y+0.1), pt(0, y))
	}
	return p
}

func TestFillDrawsDensePaths(t *testing.T) {
	t.Parallel()
	const w, h = 100, 80
	star := denseStar(50, 40, 36, 2*maxHeldSegments)
	c := mustFill(t, star, NonZero, w, h, nil)
	if got, want := area(c), math.Pi*36*18; math.Abs(got-want) > want/100 {
		t.Errorf("area = %v, want %v", got, want)
	}

	half := rectMask(t, w, h, image.Rect(0, 0, 50, h))
	m, err := Clip(t.Context(), star, NonZero, half, w, h, w*h)
	if err != nil {
		t.Fatal(err)
	}
	clipped := mustFill(t, star, NonZero, w, h, half)
	for y := range h {
		for x := range w {
			want := c.At(x, y) * half.At(x, y)
			if m.At(x, y) != want || clipped.At(x, y) != want {
				t.Fatalf("pixel %d,%d: clip %v, clipped fill %v, want %v", x, y, m.At(x, y), clipped.At(x, y), want)
			}
		}
	}

	s, err := NewShape(t.Context(), star, NonZero, w, h)
	if err != nil {
		t.Fatal(err)
	}
	if s.Held() {
		t.Fatal("the shape is held flattened")
	}
	box := image.Rect(30, 10, 60, 50)
	part, err := s.CoverageIn(t.Context(), box, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range part {
		if x, y := box.Min.X+i%box.Dx(), box.Min.Y+i/box.Dx(); v != c.At(x, y) {
			t.Fatalf("pixel %d,%d of the shape = %v, want %v", x, y, v, c.At(x, y))
		}
	}
}

func rectMask(t *testing.T, w, h int, r image.Rectangle) *surface.Mask {
	t.Helper()
	m, err := surface.NewMask(w, h, int64(w*h))
	if err != nil {
		t.Fatal(err)
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			m.A[y*w+x] = 1
		}
	}
	return m
}

// TestStreamMatchesHeld reads paths small enough to hold as streams: straight
// lines give the same values bit for bit, curves values an 8-bit pixel tells
// apart by a few steps at most.
func TestStreamMatchesHeld(t *testing.T) {
	t.Parallel()
	const w, h = 60, 50
	paths := map[string]struct {
		p     geom.Path
		slack float64
	}{
		"star":           {star(30, 25, 22), 0},
		"off the raster": {star(5, 45, 40), 0},
		"rectangle":      {rect(3.3, 4.4, 40.1, 60), 0},
		"dense star":     {denseStar(30, 25, 24, 3000), 0},
		"circle":         {circle(30, 25, 21), 0.03},
		"large circle":   {circle(400, 25, 390), 0.03},
		"nothing":        {rect(-20, -20, -10, -10), 0},
	}
	for name, tt := range paths {
		for _, rule := range []FillRule{NonZero, EvenOdd} {
			want := mustFill(t, tt.p, rule, w, h, nil)
			got, err := FillStream(t.Context(), pathStream(tt.p), rule, w, h, nil)
			if err != nil {
				t.Fatal(err)
			}
			for y := range h {
				for x := range w {
					if d := math.Abs(float64(got.At(x, y) - want.At(x, y))); d > tt.slack {
						t.Fatalf("%s, rule %d, pixel %d,%d: %v, want %v", name, rule, x, y, got.At(x, y), want.At(x, y))
					}
				}
			}
			held := &Shape{rule: rule, width: w, height: h}
			if err := held.flatten(t.Context(), tt.p); err != nil {
				t.Fatal(err)
			}
			read := &Shape{path: tt.p, rule: rule, width: w, height: h}
			box := image.Rect(2, 3, w-5, h)
			if tt.slack == 0 && !slices.Equal(mustSample(t, read, box), mustSample(t, held, box)) {
				t.Errorf("%s, rule %d: the samples of the stream differ", name, rule)
			}
		}
	}
}

// TestStreamCountsCrowdedRows checks that the scan of curves of many chords in
// one row takes the memory of the row, not of the chords.
func TestStreamCountsCrowdedRows(t *testing.T) {
	const w, h, curves = 600, 8, 1 << 14
	p := curls(w, 3, curves/2)
	c, err := countRows(t.Context(), pathStream(p), w, h)
	if err != nil {
		t.Fatal(err)
	}
	if c.active[3] < 64*curves {
		t.Fatalf("%d edges in the row, want 64 a curve or more", c.active[3])
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	mustFill(t, p, NonZero, w, h, nil)
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 48<<20 {
		t.Errorf("%d bytes allocated, want at most 48 MiB, near half of what the edges of the chords take", got)
	}
}

// TestCrowdedRowMatchesSortedRow gives one row the same edges both ways.
func TestCrowdedRowMatchesSortedRow(t *testing.T) {
	t.Parallel()
	const w, bx0, top = 40, 7, 3
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a fixed seed, for the same edges each run
	for _, rule := range []FillRule{NonZero, EvenOdd} {
		for range 50 {
			crowded := newCrowdedRow(w, subBands)
			crowded.cuts = uniformCuts(nil, top)
			sorted, diff, got := make([]float64, w), make([]float64, w+1), make([]float64, w)
			var edges []edge
			for i := range 6 {
				// The two sides of a shape, from a cut the row has anyway.
				from := top - 1.0
				if i > 3 {
					from = top + float64(i-3)/subBands
				}
				for _, dir := range []int{1, -1} {
					x := bx0 + r.Float64()*w
					e := edge{x0: x, y0: from, x1: x, y1: top + 2, dir: dir}
					edges = append(edges, e)
					crowded.add(&e, bx0)
				}
			}
			scanRow(sorted, diff, edges, nil, nil, rule, bx0, top)
			crowded.read(rule, got)
			run := 0.0
			for x := range sorted {
				run += diff[x]
				if d := math.Abs(got[x] - sorted[x] - run); d > 12.0/2/crowdedCells {
					t.Fatalf("rule %d, pixel %d: %v, want %v", rule, x, got[x], sorted[x]+run)
				}
			}
			for _, turn := range crowded.turns {
				if turn != 0 {
					t.Fatal("the row is not clear after it is read")
				}
			}
		}
	}
}

// addDots adds n rectangles side by side to p, from y0 to y1 and over the first share
// of each nth of w.
func addDots(p *geom.Path, w float64, n int, share, y0, y1 float64) {
	pitch := w / float64(n)
	for i := range n {
		x := float64(i) * pitch
		p.MoveTo(pt(x, y0))
		p.LineTo(pt(x+pitch*share, y0))
		p.LineTo(pt(x+pitch*share, y1))
		p.LineTo(pt(x, y1))
		p.Close()
	}
}

// checkColumns checks that each column of c, a raster of height h, adds up to want, as
// near as an 8-bit value tells.
func checkColumns(t *testing.T, name string, c *Coverage, w, h int, want float64) {
	t.Helper()
	for x := range w {
		sum := 0.0
		for y := range h {
			sum += float64(c.At(x, y))
		}
		if math.Abs(sum-want) > 1.0/255 {
			t.Fatalf("%s, column %d: %v, want %v", name, x, sum, want)
		}
	}
}

// TestCrowdedRowKeepsItsCuts fills dotted hairlines a tenth of a pixel tall, of
// more edges than a row sorts, held and read as a stream. Each is filled alone and
// with rectangles, too thin to see, whose ends lie at more heights than a row has
// cuts.
func TestCrowdedRowKeepsItsCuts(t *testing.T) {
	t.Parallel()
	const w, h, thick, others = 100, 3, 0.1, 2 * maxRowVertexCuts
	for i := range 19 {
		y := 1 + float64(i)/20
		for _, crossed := range []bool{false, true} {
			var p geom.Path
			if crossed {
				for j := range others {
					addDots(&p, w, 1, 1e-6, 1+(float64(j)+0.5)/others, 2)
				}
			}
			addDots(&p, w, 3*maxSortedEdges, 0.5, y, y+thick)
			name := fmt.Sprintf("at %v, crossed %v", y, crossed)
			checkColumns(t, name+", held", mustFill(t, p, NonZero, w, h, nil), w, h, thick/2)
			c, err := FillStream(t.Context(), pathStream(p), NonZero, w, h, nil)
			if err != nil {
				t.Fatal(err)
			}
			checkColumns(t, name+", stream", c, w, h, thick/2)
		}
	}
}

// TestStreamReadsWideRowsInParts reads a hairline whose bands take more memory
// than a strip may, and one in a row too wide to be crowded.
func TestStreamReadsWideRowsInParts(t *testing.T) {
	t.Parallel()
	const h, thick = 2, 0.1
	for _, tt := range []struct{ w, dots, reads int }{
		{7000, 145_000, 3},
		{maxCrowdedWidth + 1, maxSortedEdges, 2},
	} {
		var p geom.Path
		addDots(&p, float64(tt.w), tt.dots, 0.5, 0.33, 0.33+thick)
		s := pathStream(p)
		reads, read := 0, s.Read
		s.Steps = 1 // as few curves of many chords have
		s.Read = func(ctx context.Context, box geom.Rect, use func([]geom.Point)) error {
			reads++
			return read(ctx, box, use)
		}
		c, err := FillStream(t.Context(), s, NonZero, tt.w, h, nil)
		if err != nil {
			t.Fatal(err)
		}
		if reads != tt.reads {
			t.Errorf("width %d: the path is read %d times, want %d", tt.w, reads, tt.reads)
		}
		if got, want := area(c), thick/2*float64(tt.w); math.Abs(got-want) > want/100 {
			t.Errorf("width %d: area = %v, want %v", tt.w, got, want)
		}
	}
}

// TestFillCurvesOfAnySize fills curves whose control points lie far outside
// the raster: a half plane whose edge passes through it.
func TestFillCurvesOfAnySize(t *testing.T) {
	t.Parallel()
	for _, far := range []float64{1e4, 1e8, 1e30, 1e300} {
		var p geom.Path
		p.MoveTo(pt(5, -far))
		p.CubicTo(pt(5, -far/3), pt(5, far/3), pt(5, far))
		p.LineTo(pt(-far, far))
		p.LineTo(pt(-far, -far))
		if got := area(mustFill(t, p, NonZero, 10, 10, nil)); math.Abs(got-50) > 1e-6 {
			t.Errorf("control points at %g: area = %v, want 50", far, got)
		}
	}
}

func TestDenseFillStopsWithItsContext(t *testing.T) {
	t.Parallel()
	for name, p := range map[string]geom.Path{
		"held":   denseStar(300, 300, 280, maxHeldSegments-1),
		"stream": denseStar(300, 300, 280, maxHeldSegments+1),
	} {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Fill(ctx, p, NonZero, 600, 600, nil); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: err = %v, want context.Canceled", name, err)
		}
	}
}

func BenchmarkFillDense(b *testing.B) {
	p := denseStar(300, 300, 280, 1<<20)
	for b.Loop() {
		if _, err := Fill(b.Context(), p, NonZero, 600, 600, nil); err != nil {
			b.Fatal(err)
		}
	}
}
