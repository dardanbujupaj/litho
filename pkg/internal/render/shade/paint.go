package shade

import (
	"context"
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/render/geom"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// Bounds on the work of subdividing patches. A patch is flattened into a
// grid of cells, two triangles each, sized from its device extent.
//
// patchCellPixels is the target cell side: four pixels keeps the chord of a
// curved edge within a small fraction of a pixel of the curve for any patch
// whose edges bend less than a semicircle per cell row.
//
// maxPatchGrid caps the cells per patch side, and maxPatchCells the cells
// over the whole mesh: a file can declare a patch spanning the page or
// hundreds of thousands of patches, and the grid of each grows with the
// square of its size. A patch keeps at least one cell, so a mesh of more
// than maxPatchCells patches draws one for each. Anti-DoS, not
// spec-mandated: ISO 32000-1, 8.7.4.5.7 leaves the subdivision to the
// renderer. 64 cells per side is 16 pixels per cell on a 1024-pixel patch;
// 1<<22 cells is 8 million triangles.
//
// # Corpus evidence
//
//   - All corpora: the largest patch mesh holds 1,455 patches, which the
//     cell budget still grants a 53-cell side each.
const (
	patchCellPixels = 4
	maxPatchGrid    = 64
	maxPatchCells   = 1 << 22
)

// checkCtxPixels is how many pixels a mesh rasterises, or scans to colour
// one of its parts, between context checks. Mesh rasterisation costs the sum
// of its triangles' areas, which a file can make large with overlapping
// triangles: [meshOverdraw] bounds the pixels, and the deadline the caller
// sets through ctx the time.
const checkCtxPixels = 1 << 16

// meshOverdraw bounds the pixels a mesh may visit while it is rasterised. A
// triangle costs the pixels of its bounding box inside the paint area, so a file
// can make one paint cost the area many times over with overlapping or sliver
// triangles, and a deadline is the only other bound. The budget is
// meshOverdraw times the pixels of the buffer's area, and never less than
// [Target.MaxVisits]; past it painting fails with [ErrTooLarge]. The area is
// what the mesh reaches inside the clip, or the whole clip where a background
// is painted and for a mesh read in parts. Anti-DoS, not spec-mandated: ISO
// 32000-1, 8.7.4.5.5 to 8.7.4.5.8 put no bound on the overlap of a mesh's
// primitives.
//
// A mesh that tiles its area visits each pixel about twice, the bounding box
// of a triangle being twice its area, and a patch mesh's cells, four pixels
// a side, about the same. 256 leaves room for meshes that overlap themselves
// a hundred times.
const meshOverdraw = 256

// insideTolerance widens the barycentric inside test so that a pixel centre
// on an edge two triangles share is never missed by both through rounding.
const insideTolerance = 1e-9

// patchSeamReach is how far, in device pixels, past a patch cell's chords a
// pixel centre no primitive covers still takes the cell's colour, on top of
// how far the chords stray from the patch's curved edges ([chordReach]).
// Patches a mesh means to abut leave seams between them: each is flattened
// on its own grid, so the chords of an edge two patches share differ when
// their grids do, and a patch of flag 0 (ISO 32000-1, 8.7.4.5.7) restates the
// edge it shares in coordinates the producer rounded. A pixel centre in such a
// seam, which the patches' surfaces cover, showed the backdrop: a pinhole. A
// reach fills only a pixel the primitives cover on both sides of
// ([meshBuffer.enclosed]), so the mesh's outer edge stays where its chords
// put it. Not spec-mandated: 8.7.4.5.7 leaves the subdivision to the
// renderer. A sixteenth of a pixel is the smallest power of two that closes
// every seam measured.
//
// maxPatchReach caps the whole reach at half a pixel, where a centre past it
// lies in another pixel's half: a patch whose edges bend so far within one
// cell is drawn with the chords' own error.
//
// # Corpus evidence
//
//   - pdfcpu pkg_testdata__VectorApple: three type 7 meshes of 1,455, 788 and
//     245 flag 0 patches left 12 pinholes at 72 dpi, 20 at 300 and 32 at 600,
//     where poppler 26.09.0 and PDFium draw none, and the raster fallback's
//     composite carried them into a redacted page. Patches sharing one grid
//     still left 12 at 600. A reach of a thirty-second of a pixel left 1 at
//     96, 450 and 600 dpi; a sixteenth leaves none from 72 to 1200 dpi.
//   - pdfjs personwithdog.pdf: a reach that also moved the outer edge painted
//     103 more pixels apart from poppler along a clipped head; filling only
//     enclosed pixels changes 2, and 232 pixels differ from poppler where 234
//     did. The other five pdfjs patch meshes change by 2 pixels or none.
const (
	patchSeamReach = 1.0 / 16
	maxPatchReach  = 0.5
)

// Converter converts colour components in a shading's colour space to sRGB
// channels in [0, 1]. The integrator implements it over the colour space
// [Shading.ColorSpace] names; comps holds [Shading.Components] values and is
// reused across calls.
type Converter interface {
	RGB(comps []float64) (r, g, b float32)
}

// Target is where a shading is painted.
type Target struct {
	// Canvas receives the shading, composited with the Normal blend mode.
	Canvas *surface.Canvas
	// Clip, when not nil, has the canvas's size and scales the paint pixel
	// by pixel: the clip for the sh operator, the shape's coverage times
	// the clip for a pattern fill.
	Clip *surface.Mask
	// ClipRect, when not empty, is the part of the canvas Clip covers,
	// Clip then having its size: the canvas pixels outside it are clipped
	// away.
	ClipRect image.Rectangle
	// Opacity is the constant alpha (ISO 32000-1, 11.6.4.4). The zero value
	// paints opaque.
	Opacity surface.Opacity
	// Convert maps the shading's colour components to sRGB.
	Convert Converter
	// MaxVisits is how many pixels the primitives of a mesh may visit over an
	// area too small for [meshOverdraw] times its own to allow as many.
	MaxVisits int64
	// Visited, when not nil, gains the work a paint takes past reading the
	// clip at each pixel, in pixels visited by the primitives of a mesh: those,
	// one for each value of a mesh it draws and one for each it reads again
	// ([New]), [colorVisits] for each pixel coloured and [functionVisits] for
	// each a function-based shading evaluates its function at.
	Visited *int64
}

// How many pixels a mesh visits in the time one pixel is coloured, and the function
// of a function-based shading takes, a PostScript function of ten operators.
const (
	colorVisits    = 4
	functionVisits = 24
)

// Paint paints the shading as the sh operator does (ISO 32000-1, 8.7.4.2):
// over the whole clip, through toDevice, the matrix from shading space to
// device space. /Background is ignored, as Table 78 requires of sh; /BBox
// clips.
//
// A singular toDevice paints nothing. An inconsistent t returns [ErrTarget],
// and a mesh that visits its pixels too often [ErrTooLarge].
func (s *Shading) Paint(ctx context.Context, t Target, toDevice geom.Matrix) error {
	return s.paint(ctx, t, toDevice, false)
}

// region is a half-open pixel rectangle.
type region struct{ x0, y0, x1, y1 int }

func (r region) empty() bool { return r.x0 >= r.x1 || r.y0 >= r.y1 }

// painter carries one paint call.
type painter struct {
	s        *Shading
	t        Target
	toDevice geom.Matrix
	inv      geom.Matrix // device to shading space
	area     region

	rgbRamp []float32 // rampSize RGB triples
	hasBG   bool
	bg      [3]float32
	comps   []float64 // scratch, ncomp values
	visited int64     // for [Target.Visited]
}

func (s *Shading) paint(ctx context.Context, t Target, toDevice geom.Matrix, withBackground bool) error {
	if t.Canvas == nil || t.Convert == nil {
		return fmt.Errorf("%w: a canvas and a converter are required", ErrTarget)
	}
	switch {
	case t.Clip == nil:
	case t.ClipRect.Empty():
		if t.Clip.Width != t.Canvas.Width || t.Clip.Height != t.Canvas.Height {
			return fmt.Errorf("%w: clip is %dx%d, canvas %dx%d", ErrTarget,
				t.Clip.Width, t.Clip.Height, t.Canvas.Width, t.Canvas.Height)
		}
	case t.Clip.Width != t.ClipRect.Dx() || t.Clip.Height != t.ClipRect.Dy() || !t.ClipRect.In(image.Rect(0, 0, t.Canvas.Width, t.Canvas.Height)):
		return fmt.Errorf("%w: clip is %dx%d over %v, canvas %dx%d", ErrTarget,
			t.Clip.Width, t.Clip.Height, t.ClipRect, t.Canvas.Width, t.Canvas.Height)
	}
	if t.Opacity.Transparent() {
		return nil
	}
	inv, invertible := toDevice.Invert()
	if !invertible {
		return nil
	}
	p := &painter{s: s, t: t, toDevice: toDevice, inv: inv, area: clipBounds(t), comps: make([]float64, s.ncomp)}
	if t.Visited != nil {
		defer func() { *t.Visited += p.visited }()
	}
	if p.area.empty() {
		return nil
	}
	if withBackground && s.background != nil {
		p.hasBG = true
		copy(p.comps, s.background)
		p.bg[0], p.bg[1], p.bg[2] = t.Convert.RGB(p.comps)
	}
	if s.ramp != nil {
		p.rgbRamp = make([]float32, 3*rampSize)
		for i := range rampSize {
			copy(p.comps, s.ramp[i*s.ncomp:(i+1)*s.ncomp])
			p.rgbRamp[3*i], p.rgbRamp[3*i+1], p.rgbRamp[3*i+2] = t.Convert.RGB(p.comps)
		}
	}

	switch s.kind {
	case 1:
		return p.paintFunctionBased(ctx)
	case 2:
		return p.paintPerPixel(ctx, p.axial)
	case 3:
		return p.paintPerPixel(ctx, p.radial)
	}
	return p.paintMesh(ctx)
}

// clipBounds returns the canvas rectangle holding every pixel the clip lets
// through, the whole canvas without a clip.
func clipBounds(t Target) region {
	if t.Clip == nil {
		return region{0, 0, t.Canvas.Width, t.Canvas.Height}
	}
	r := region{t.Clip.Width, t.Clip.Height, 0, 0}
	for y := range t.Clip.Height {
		row := t.Clip.A[y*t.Clip.Width : (y+1)*t.Clip.Width]
		// A row is read from each end to its first pixel let through, so
		// the inside of a clip is not read.
		first := 0
		for first < len(row) && !(row[first] > 0) {
			first++
		}
		if first == len(row) {
			continue
		}
		last := len(row) - 1
		for !(row[last] > 0) {
			last--
		}
		r.x0, r.x1 = min(r.x0, first), max(r.x1, last+1)
		r.y0, r.y1 = min(r.y0, y), y+1
	}
	if !t.ClipRect.Empty() && !r.empty() {
		at := t.ClipRect.Min
		r = region{r.x0 + at.X, r.y0 + at.Y, r.x1 + at.X, r.y1 + at.Y}
	}
	return r
}

// clipRow returns the clip over the pixels [x0, x1) of row y, nil without a
// clip. The pixels lie in the area of [clipBounds], so within t.ClipRect.
func (p *painter) clipRow(y, x0, x1 int) []float32 {
	c := p.t.Clip
	if c == nil {
		return nil
	}
	if at := p.t.ClipRect; !at.Empty() {
		y, x0, x1 = y-at.Min.Y, x0-at.Min.X, x1-at.Min.X
	}
	return c.A[y*c.Width+x0 : y*c.Width+x1] // fits int: pixels of the clip
}

// inBBox reports whether the shading-space point q lies inside /BBox, or
// true when there is none.
func (p *painter) inBBox(q geom.Point) bool {
	if !p.s.hasBBox {
		return true
	}
	b := p.s.bbox
	return q.X >= b.Min.X && q.X <= b.Max.X && q.Y >= b.Min.Y && q.Y <= b.Max.Y
}

// sampler returns the colour at the shading-space point q, and false where
// the shading paints nothing.
type sampler func(q geom.Point) (r, g, b float32, ok bool)

// paintPerPixel samples every pixel centre of the area in shading space.
// Cost: one inverse transform and one sample per pixel.
func (p *painter) paintPerPixel(ctx context.Context, sample sampler) error {
	alpha := p.t.Opacity.Alpha()
	for y := p.area.y0; y < p.area.y1; y++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("painting shading: %w", err)
		}
		clip := p.clipRow(y, p.area.x0, p.area.x1)
		for x := p.area.x0; x < p.area.x1; x++ {
			cov := alpha
			if clip != nil {
				cov *= clip[x-p.area.x0]
			}
			if cov <= 0 {
				continue
			}
			q := p.inv.Apply(geom.Point{X: float64(x) + 0.5, Y: float64(y) + 0.5})
			r, g, b, ok := float32(0), float32(0), float32(0), false
			if p.inBBox(q) {
				r, g, b, ok = sample(q)
			}
			if !ok {
				if !p.hasBG {
					continue
				}
				r, g, b = p.bg[0], p.bg[1], p.bg[2]
			}
			p.t.Canvas.BlendOver(x, y, r, g, b, cov)
			p.visited += colorVisits
		}
	}
	return nil
}

// paintFunctionBased paints a type 1 shading (8.7.4.5.2): /Matrix maps the
// /Domain rectangle into shading space, and the function is evaluated at
// every pixel's preimage inside it. Nothing is painted outside /Domain.
// The two-input function cannot be tabulated in one dimension, so each
// pixel costs a function evaluation and a conversion.
func (p *painter) paintFunctionBased(ctx context.Context) error {
	toDomain, invertible := p.s.matrix.Invert()
	if !invertible {
		if !p.hasBG {
			return nil
		}
		return p.paintPerPixel(ctx, func(geom.Point) (float32, float32, float32, bool) { return 0, 0, 0, false })
	}
	d := p.s.domain
	xlo, xhi := min(d[0], d[1]), max(d[0], d[1])
	ylo, yhi := min(d[2], d[3]), max(d[2], d[3])
	in := make([]float64, 2)
	var evalErr error
	err := p.paintPerPixel(ctx, func(q geom.Point) (float32, float32, float32, bool) {
		u := toDomain.Apply(q)
		if evalErr != nil || u.X < xlo || u.X > xhi || u.Y < ylo || u.Y > yhi {
			return 0, 0, 0, false
		}
		in[0], in[1] = u.X, u.Y
		p.visited += functionVisits
		if evalErr = p.s.evalFuncs(in, p.comps); evalErr != nil {
			return 0, 0, 0, false
		}
		r, g, b := p.t.Convert.RGB(p.comps)
		return r, g, b, true
	})
	if err != nil {
		return err
	}
	if evalErr != nil {
		return fmt.Errorf("painting function-based shading: %w", evalErr)
	}
	return nil
}

// axial samples a type 2 shading (8.7.4.5.3, Table 80): the parameter s of
// the projection of q onto the axis, clamped to [0, 1] where /Extend
// extends that end and unpainted beyond an end it does not extend, maps to
// t = t0 + s(t1 - t0). An axis of zero length paints nothing.
func (p *painter) axial(q geom.Point) (r, g, b float32, ok bool) {
	c := p.s.coords
	dx, dy := c[2]-c[0], c[3]-c[1]
	den := float64(dx*dx) + float64(dy*dy)
	if den == 0 {
		return 0, 0, 0, false
	}
	s := (float64((q.X-c[0])*dx) + float64((q.Y-c[1])*dy)) / den
	switch {
	case s < 0:
		if !p.s.extend[0] {
			return 0, 0, 0, false
		}
		s = 0
	case s > 1:
		if !p.s.extend[1] {
			return 0, 0, 0, false
		}
		s = 1
	}
	r, g, b = p.rampAt(p.s.t0 + float64(s*(p.s.t1-p.s.t0)))
	return r, g, b, true
}

// radial samples a type 3 shading (8.7.4.5.4, Table 81). The shading is the
// family of circles with centre c(s) = c0 + s(c1 - c0) and radius
// r(s) = r0 + s(r1 - r0), each painted in the colour of t = t0 + s(t1 - t0),
// and a circle with a larger s paints over one with a smaller s. So q takes
// the colour of the largest s whose circle passes through it with a
// non-negative radius, s limited to [0, 1] except at an extended end, where
// the circles beyond keep the end's colour.
//
// |q - c(s)| = r(s) is the quadratic a s² - 2b s + c = 0 with
// a = |c1 - c0|² - (r1 - r0)², b = (q - c0)·(c1 - c0) + r0 (r1 - r0) and
// c = |q - c0|² - r0², solved for its larger root first.
func (p *painter) radial(q geom.Point) (r, g, b float32, ok bool) {
	c := p.s.coords
	cdx, cdy, dr := c[3]-c[0], c[4]-c[1], c[5]-c[2]
	pdx, pdy := q.X-c[0], q.Y-c[1]
	qa := float64(cdx*cdx) + float64(cdy*cdy) - float64(dr*dr)
	qb := float64(pdx*cdx) + float64(pdy*cdy) + float64(c[2]*dr)
	qc := float64(pdx*pdx) + float64(pdy*pdy) - float64(c[2]*c[2])

	valid := func(s float64) bool {
		if math.IsNaN(s) || c[2]+float64(s*dr) < 0 {
			return false
		}
		return (s >= 0 || p.s.extend[0]) && (s <= 1 || p.s.extend[1])
	}
	s := math.NaN()
	if qa == 0 {
		// The radius grows exactly as fast as the centre moves: one root.
		if qb != 0 && valid(qc/(2*qb)) {
			s = qc / (2 * qb)
		}
	} else {
		disc := float64(qb*qb) - float64(qa*qc)
		if disc < 0 {
			return 0, 0, 0, false
		}
		sq := math.Sqrt(disc)
		hi, lo := (qb+sq)/qa, (qb-sq)/qa
		if hi < lo {
			hi, lo = lo, hi
		}
		switch {
		case valid(hi):
			s = hi
		case valid(lo):
			s = lo
		}
	}
	if math.IsNaN(s) {
		return 0, 0, 0, false
	}
	s = min(max(s, 0), 1)
	r, g, b = p.rampAt(p.s.t0 + float64(s*(p.s.t1-p.s.t0)))
	return r, g, b, true
}

// rampAt interpolates the converted ramp at parameter t, clamped to the
// ramp's range as the function clamps its input to /Domain (7.10.1).
func (p *painter) rampAt(t float64) (r, g, b float32) {
	lo, hi := p.s.rampLo, p.s.rampHi
	x := 0.0
	if hi != lo {
		x = (t - lo) / (hi - lo) * (rampSize - 1)
	}
	if math.IsNaN(x) || x < 0 {
		x = 0
	}
	x = min(x, rampSize-1)
	i := min(int(x), rampSize-2)
	f := float32(x - float64(i))
	a, c := p.rgbRamp[3*i:3*i+3], p.rgbRamp[3*i+3:3*i+6]
	return a[0] + float32(f*(c[0]-a[0])), a[1] + float32(f*(c[1]-a[1])), a[2] + float32(f*(c[2]-a[2]))
}

// meshBuffer records, per pixel of the paint area, which triangle or patch
// covers its centre last and where: barycentric weights (a, b) of a
// triangle's second and third vertices, or the (u, v) of a patch. Colours
// are resolved after every primitive is drawn, or after each part of a mesh
// read in parts, and a pixel covered twice is composited once. exact marks
// the pixels a primitive covers, not only reaches ([patchSeamReach]): a reach
// never takes a pixel from the primitive covering it.
type meshBuffer struct {
	area    region
	w       int
	prim    []int32
	a, b    []float32
	exact   []bool
	visited int
	// rgb holds the colours of the pixels of prim [colored], three a pixel, nil
	// for a mesh drawn in one part.
	rgb []float32
	// work is what is left of the pixels the mesh may visit (meshOverdraw).
	work int64
}

// enclosed reports whether the primitives cover, not only reach, the pixels
// on both sides of (x, y) along a row, a column or a diagonal: a pixel in a
// seam between patches, which a reach may fill, and not one along the
// mesh's outer edge, which no reach moves.
func (mb *meshBuffer) enclosed(x, y int) bool {
	covered := func(x, y int) bool {
		if x < mb.area.x0 || x >= mb.area.x1 || y < mb.area.y0 || y >= mb.area.y1 {
			return false
		}
		return mb.exact[(y-mb.area.y0)*mb.w+(x-mb.area.x0)]
	}
	for _, d := range [4][2]int{{1, 0}, {0, 1}, {1, 1}, {1, -1}} {
		if covered(x-d[0], y-d[1]) && covered(x+d[0], y+d[1]) {
			return true
		}
	}
	return false
}

// colored marks in [meshBuffer] a pixel whose colour is resolved.
const colored = -2

// paintMesh rasterises a type 4 to 7 shading. Triangles are drawn in stream
// order and patch cells in increasing v, then u, so where the geometry
// overlaps itself the later primitive wins, which 8.7.4.5.5 and 8.7.4.5.7
// require.
func (p *painter) paintMesh(ctx context.Context) error {
	area := p.area
	// A background covers the whole area; without one only the mesh's
	// reach needs a buffer.
	if !p.hasBG {
		mb, ok := p.meshDeviceBounds()
		if !ok {
			return nil
		}
		area = region{max(area.x0, mb.x0), max(area.y0, mb.y0), min(area.x1, mb.x1), min(area.y1, mb.y1)}
		if area.empty() {
			return nil
		}
	}
	buf := p.newMeshBuffer(area)
	defer func(most int64) { p.visited += most - buf.work }(buf.work)
	if p.s.long == nil {
		if err := p.drawMesh(ctx, buf, &p.s.mesh); err != nil {
			return err
		}
		return p.resolveMesh(ctx, buf)
	}
	data, err := p.s.long.decode(ctx)
	if err != nil {
		return err
	}
	return p.paintLong(ctx, buf, newMeshReader(data, p.s.long.params, maxMeshValues))
}

func (p *painter) newMeshBuffer(area region) *meshBuffer {
	w, h := area.x1-area.x0, area.y1-area.y0
	buf := &meshBuffer{
		area: area, w: w, prim: make([]int32, w*h), a: make([]float32, w*h), b: make([]float32, w*h), exact: make([]bool, w*h), // fits int: area within the Target canvas or clip, held to MaxRenderPixels
		work: max(meshOverdraw*int64(w)*int64(h), p.t.MaxVisits),
	}
	for i := range buf.prim {
		buf.prim[i] = -1
	}
	return buf
}

// paintLong draws the parts of a mesh too large to hold, each colouring the
// pixels it takes before the next one is read.
func (p *painter) paintLong(ctx context.Context, buf *meshBuffer, r *meshReader) error {
	defer func() { p.visited += r.values }()
	buf.rgb = make([]float32, 3*len(buf.prim)) // fits int: three a pixel of the buffer
	vals := make([]float64, p.s.nvals)
	m := &mesh{}
	for !r.done {
		if err := r.next(ctx, m); err != nil {
			return err
		}
		if err := p.drawMesh(ctx, buf, m); err != nil {
			return err
		}
		for i, prim := range buf.prim {
			if i%checkCtxPixels == 0 {
				if err := ctx.Err(); err != nil {
					return fmt.Errorf("painting shading mesh: %w", err)
				}
			}
			if prim < 0 {
				continue
			}
			px := buf.rgb[3*i:][:3] // fits int: a pixel of the buffer
			px[0], px[1], px[2] = p.meshColor(m, prim, float64(buf.a[i]), float64(buf.b[i]), vals)
			buf.prim[i] = colored
		}
	}
	return p.resolveMesh(ctx, buf)
}

// drawMesh records the pixels the triangles or patches of m take.
func (p *painter) drawMesh(ctx context.Context, buf *meshBuffer, m *mesh) error {
	p.visited += m.size()
	if len(m.patches) > 0 {
		return p.drawPatches(ctx, buf, m)
	}
	ident := [3][2]float32{{0, 0}, {1, 0}, {0, 1}}
	for i, tri := range m.tris {
		if i%checkCtxEvery == 0 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("rasterising shading mesh: %w", err)
			}
		}
		d := [3]geom.Point{
			p.toDevice.Apply(m.points[tri[0]]),
			p.toDevice.Apply(m.points[tri[1]]),
			p.toDevice.Apply(m.points[tri[2]]),
		}
		if err := buf.triangle(ctx, d, ident, int32(i), 0); err != nil { //nolint:gosec // len(tris) is bounded by maxMeshValues, which fits int32
			return err
		}
	}
	return nil
}

// meshDeviceBounds returns the device pixels the mesh's geometry can reach, the
// whole area for a mesh not held.
func (p *painter) meshDeviceBounds() (region, bool) {
	if p.s.long != nil {
		return p.area, true
	}
	// A mesh holds up to a million points, so their box is taken a buffer at a
	// time: a full one gives way to the two corners of its box.
	var buf [64]geom.Point
	path := geom.Path{Pts: buf[:0]}
	add := func(pt geom.Point) {
		if len(path.Pts) == len(buf) {
			r, _ := path.Bounds()
			path.Pts = append(path.Pts[:0], r.Min, r.Max)
		}
		path.Pts = append(path.Pts, p.toDevice.Apply(pt))
	}
	for _, pt := range p.s.mesh.points {
		add(pt)
	}
	for i := range p.s.mesh.patches {
		for _, pt := range p.s.mesh.patches[i].p {
			add(pt)
		}
	}
	r, ok := path.Bounds()
	if !ok {
		return region{}, false
	}
	return pixelSpan(r, p.area), true
}

// pixelSpan returns the pixels of within whose centres r can contain.
func pixelSpan(r geom.Rect, within region) region {
	return region{
		x0: numeric.ClampInt(math.Ceil(r.Min.X-0.5), within.x0, within.x1),
		y0: numeric.ClampInt(math.Ceil(r.Min.Y-0.5), within.y0, within.y1),
		x1: numeric.ClampInt(math.Floor(r.Max.X-0.5)+1, within.x0, within.x1),
		y1: numeric.ClampInt(math.Floor(r.Max.Y-0.5)+1, within.y0, within.y1),
	}
}

// triangle records prim at every pixel centre inside the device triangle d,
// with the attributes attr interpolated barycentrically, and at every centre
// within reach device pixels of it that no primitive covers, with the
// attributes of a point of the triangle near it. Cost: the pixels of the
// triangle's bounding box, grown by reach, inside the area.
func (mb *meshBuffer) triangle(ctx context.Context, d [3]geom.Point, attr [3][2]float32, prim int32, reach float64) error {
	// The sides of the triangle from d[0].
	ux, uy := d[1].X-d[0].X, d[1].Y-d[0].Y
	vx, vy := d[2].X-d[0].X, d[2].Y-d[0].Y
	area := float64(ux*vy) - float64(vx*uy)
	if area == 0 || !numeric.Finite(area) {
		return nil
	}
	var path geom.Path
	path.Pts = d[:]
	box, _ := path.Bounds()
	box.Min.X, box.Min.Y = box.Min.X-reach, box.Min.Y-reach
	box.Max.X, box.Max.Y = box.Max.X+reach, box.Max.Y+reach
	// A barycentric weight is the distance to the edge opposite its vertex
	// over the triangle's height there, so a centre reach past that edge
	// weighs -reach times the edge's length over twice the triangle's area.
	var near [3]float64
	for k := range 3 {
		e0, e1 := d[(k+1)%3], d[(k+2)%3]
		near[k] = insideTolerance + reach*detmath.Hypot(e1.X-e0.X, e1.Y-e0.Y)/math.Abs(area)
	}
	span := pixelSpan(box, mb.area)
	for y := span.y0; y < span.y1; y++ {
		mb.work -= int64(span.x1 - span.x0)
		if mb.work < 0 {
			return fmt.Errorf("%w: the triangles of a mesh lie over one another too often", ErrTooLarge)
		}
		mb.visited += span.x1 - span.x0
		if mb.visited >= checkCtxPixels {
			mb.visited = 0
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("rasterising shading mesh: %w", err)
			}
		}
		// The pixel centre from d[0], and the products one row shares.
		py := float64(y) + 0.5 - d[0].Y
		vpy, upy := float64(vx*py), float64(ux*py)
		for x := span.x0; x < span.x1; x++ {
			px := float64(x) + 0.5 - d[0].X
			w1 := (float64(px*vy) - vpy) / area
			w2 := (upy - float64(px*uy)) / area
			w0 := 1 - w1 - w2
			if w0 < -near[0] || w1 < -near[1] || w2 < -near[2] {
				continue
			}
			i := (y-mb.area.y0)*mb.w + (x - mb.area.x0)
			if w0 < -insideTolerance || w1 < -insideTolerance || w2 < -insideTolerance {
				if mb.exact[i] {
					continue
				}
				w0, w1, w2 = max(w0, 0), max(w1, 0), max(w2, 0)
				sum := w0 + w1 + w2
				w0, w1, w2 = w0/sum, w1/sum, w2/sum
			} else {
				mb.exact[i] = true
			}
			mb.prim[i] = prim
			mb.a[i] = float32(float32(w0)*attr[0][0]) + float32(float32(w1)*attr[1][0]) + float32(float32(w2)*attr[2][0])
			mb.b[i] = float32(float32(w0)*attr[0][1]) + float32(float32(w1)*attr[1][1]) + float32(float32(w2)*attr[2][1])
		}
	}
	return nil
}

// drawPatches flattens each patch into a grid of cells and rasterises them.
// The surface is the bicubic tensor product S(u, v) = Σ p_ij B_i(u) B_j(v)
// of 8.7.4.5.8, a Coons patch having had its interior points derived; an
// affine map commutes with it, so the control points are mapped to device
// space first.
func (p *painter) drawPatches(ctx context.Context, mb *meshBuffer, m *mesh) error {
	perPatch := max(1, int(math.Sqrt(float64(maxPatchCells)/float64(p.s.npatches))))
	gridCap := min(maxPatchGrid, perPatch)
	var grid []geom.Point
	var uv []float32
	for pi := range m.patches {
		if pi%checkCtxEvery == 0 {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("rasterising shading mesh: %w", err)
			}
		}
		var dp [16]geom.Point
		var path geom.Path
		for k, pt := range m.patches[pi].p {
			dp[k] = p.toDevice.Apply(pt)
		}
		path.Pts = dp[:]
		box, _ := path.Bounds()
		extent := max(box.Max.X-box.Min.X, box.Max.Y-box.Min.Y)
		n := gridCap
		if cells := math.Ceil(extent / patchCellPixels); cells < float64(n) {
			n = max(1, int(cells))
		}
		reach := min(maxPatchReach, chordReach(&dp, n)+patchSeamReach)
		row := n + 1
		grid = slices.Grow(grid[:0], row*row) // fits int: n is at most maxPatchGrid
		uv = slices.Grow(uv[:0], 2*row*row)   // fits int: as above
		for jv := range n + 1 {
			v := float64(jv) / float64(n)
			bv := bernstein(v)
			for iu := range n + 1 {
				u := float64(iu) / float64(n)
				bu := bernstein(u)
				var pt geom.Point
				for i := range 4 {
					for j := range 4 {
						w := bu[i] * bv[j]
						pt.X += float64(w * dp[4*i+j].X)
						pt.Y += float64(w * dp[4*i+j].Y)
					}
				}
				grid = append(grid, pt)
				uv = append(uv, float32(u), float32(v))
			}
		}
		at := func(iu, jv int) (geom.Point, [2]float32) {
			k := jv*row + iu
			return grid[k], [2]float32{uv[2*k], uv[2*k+1]}
		}
		for jv := range n {
			for iu := range n {
				p00, a00 := at(iu, jv)
				p10, a10 := at(iu+1, jv)
				p11, a11 := at(iu+1, jv+1)
				p01, a01 := at(iu, jv+1)
				prim := int32(pi) //nolint:gosec // len(patches) is bounded by maxMeshValues, which fits int32
				if err := mb.triangle(ctx, [3]geom.Point{p00, p10, p11}, [3][2]float32{a00, a10, a11}, prim, reach); err != nil {
					return err
				}
				if err := mb.triangle(ctx, [3]geom.Point{p00, p11, p01}, [3][2]float32{a00, a11, a01}, prim, reach); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// chordReach bounds, in device pixels, how far the chords of the boundary
// curves of the patch dp, each cut into n equal parameter steps, stray from
// the curves: a cubic Bezier curve leaves the chord of a step h by at most
// h*h/8 times its largest second derivative, which is at most six times the
// largest second difference of its control points.
func chordReach(dp *[16]geom.Point, n int) float64 {
	d := 0.0
	second := func(a, b, c geom.Point) {
		d = max(d, detmath.Hypot(a.X-2*b.X+c.X, a.Y-2*b.Y+c.Y))
	}
	for _, k := range [2]int{0, 3} {
		for m := range 2 {
			second(dp[4*k+m], dp[4*k+m+1], dp[4*k+m+2])
			second(dp[4*m+k], dp[4*(m+1)+k], dp[4*(m+2)+k])
		}
	}
	return 0.75 * d / float64(n*n)
}

// bernstein returns the cubic Bernstein polynomials B0 to B3 at t.
func bernstein(t float64) [4]float64 {
	s := 1 - t
	return [4]float64{s * s * s, 3 * t * s * s, 3 * t * t * s, t * t * t}
}

// resolveMesh turns the buffer into colours and composites them: a
// triangle's values interpolate linearly between its vertices (8.7.4.5.5)
// and a patch's bilinearly between its corners in (u, v) (8.7.4.5.7), then
// a /Function maps the interpolated t to colour.
func (p *painter) resolveMesh(ctx context.Context, mb *meshBuffer) error {
	s := p.s
	vals := make([]float64, s.nvals)
	alpha := p.t.Opacity.Alpha()
	for y := mb.area.y0; y < mb.area.y1; y++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("painting shading mesh: %w", err)
		}
		clip := p.clipRow(y, mb.area.x0, mb.area.x1)
		for x := mb.area.x0; x < mb.area.x1; x++ {
			cov := alpha
			if clip != nil {
				cov *= clip[x-mb.area.x0]
			}
			if cov <= 0 {
				continue
			}
			i := (y-mb.area.y0)*mb.w + (x - mb.area.x0)
			prim := mb.prim[i]
			if prim != -1 && !mb.exact[i] && !mb.enclosed(x, y) {
				prim = -1
			}
			if prim != -1 && s.hasBBox && !p.inBBox(p.inv.Apply(geom.Point{X: float64(x) + 0.5, Y: float64(y) + 0.5})) {
				prim = -1
			}
			var r, g, b float32
			switch {
			case prim == colored:
				r, g, b = mb.rgb[3*i], mb.rgb[3*i+1], mb.rgb[3*i+2]
			case prim >= 0:
				r, g, b = p.meshColor(&s.mesh, prim, float64(mb.a[i]), float64(mb.b[i]), vals)
			case p.hasBG:
				r, g, b = p.bg[0], p.bg[1], p.bg[2]
			default:
				continue
			}
			p.t.Canvas.BlendOver(x, y, r, g, b, cov)
			p.visited += colorVisits
		}
	}
	return nil
}

// meshColor returns the colour of primitive prim of m at (a, b), vals being
// room for its values.
func (p *painter) meshColor(m *mesh, prim int32, a, b float64, vals []float64) (r, g, bl float32) {
	m.values(prim, a, b, vals)
	if p.s.ramp != nil {
		return p.rampAt(vals[0])
	}
	copy(p.comps, vals)
	return p.t.Convert.RGB(p.comps)
}

// values interpolates the colour values of primitive prim at (a, b) into out.
func (m *mesh) values(prim int32, a, b float64, out []float64) {
	n := len(out)
	if len(m.patches) > 0 {
		c := m.patches[prim].c
		u, v := a, b
		w := [4]float64{(1 - u) * (1 - v), (1 - u) * v, u * v, u * (1 - v)}
		for k := range out {
			out[k] = float64(w[0]*m.colors[int(c[0])+k]) + float64(w[1]*m.colors[int(c[1])+k]) +
				float64(w[2]*m.colors[int(c[2])+k]) + float64(w[3]*m.colors[int(c[3])+k])
		}
		return
	}
	tri := m.tris[prim]
	w0 := 1 - a - b
	for k := range out {
		out[k] = float64(w0*m.colors[int(tri[0])*n+k]) + float64(a*m.colors[int(tri[1])*n+k]) + float64(b*m.colors[int(tri[2])*n+k])
	}
}
