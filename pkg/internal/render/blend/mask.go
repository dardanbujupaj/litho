package blend

import (
	"context"
	"fmt"
	"image"
	"math"

	"github.com/gotenberg/litho/pkg/internal/graphics/function"
	"github.com/gotenberg/litho/pkg/internal/render/surface"
)

// transferSteps is the number of intervals a /TR transfer function is
// tabulated over before a mask is derived. Evaluating the function once per
// pixel would allocate per pixel; a table read with linear interpolation
// costs one lookup. Not a resource limit: the step, 1/1024, is a quarter of
// an 8-bit output level, so a continuous function stays exact at the
// resolution the renderer emits.
const transferSteps = 1024

// transfer is a tabulated /TR transfer function. A nil table is the
// identity.
type transfer struct{ table []float32 }

// newTransfer tabulates fn, or returns the identity for nil (the /Identity
// default of ISO 32000-1, Table 144).
func newTransfer(fn *function.Function) (transfer, error) {
	if fn == nil {
		return transfer{}, nil
	}
	// Table 144: TR is a function of one input and one output.
	if fn.Inputs() != 1 || fn.Outputs() != 1 {
		return transfer{}, fmt.Errorf("%w: %d inputs, %d outputs", ErrTransfer, fn.Inputs(), fn.Outputs())
	}
	t := transfer{table: make([]float32, transferSteps+1)}
	in := make([]float64, 1)
	for i := range t.table {
		in[0] = float64(i) / transferSteps
		out, err := fn.Eval(in)
		if err != nil {
			return transfer{}, fmt.Errorf("%w: at %g: %w", ErrTransfer, in[0], err)
		}
		t.table[i] = level(float32(out[0]))
	}
	return t, nil
}

// apply maps v through the transfer function, v clamped to [0, 1] and NaN read
// as 0.
func (t transfer) apply(v float32) float32 {
	v = level(v)
	if t.table == nil {
		return v
	}
	pos := float32(v * transferSteps)
	i := int(pos)
	if i >= transferSteps {
		return t.table[transferSteps]
	}
	frac := pos - float32(i)
	return t.table[i] + float32((t.table[i+1]-t.table[i])*frac)
}

// Mask is a soft mask over the device (ISO 32000-1, 11.6.5.2): its values
// over a rectangle of device pixels, and one value everywhere else. A mask
// derived from a group holds values over the pixels painted in the group
// alone, since outside them the group is transparent and the mask constant,
// so a small drawing makes a small mask whatever the size of its group.
//
// A mask derived from a group rendered at a fraction of the device
// resolution ([Mask.Coarse]) holds one value for a square of device pixels
// and reads between them bilinearly.
//
// A Mask is immutable and safe for concurrent reads.
type Mask struct {
	values  *surface.Mask
	origin  image.Point
	outside float32
	// scale is how many device pixels one value spans along each axis, 1
	// at device resolution.
	scale int
	// read is the pixel of the coarse grid's device that the device pixel
	// (0, 0) the mask is read at is, the grid's squares counted from that
	// device's corner ([Mask.Coarse]).
	read image.Point
}

// NewMask returns the mask holding values, whose pixel (0, 0) is device
// pixel origin, and outside, clamped to [0, 1], everywhere else. values is
// not nil and holds values in [0, 1]. The mask reads them without a copy:
// don't change them afterwards.
func NewMask(values *surface.Mask, origin image.Point, outside float32) *Mask {
	return &Mask{values: values, origin: origin, outside: level(outside), scale: 1}
}

// ConstantMask returns the mask whose value is v, clamped to [0, 1], at every
// device pixel. A mask of 0 hides everything painted through it.
func ConstantMask(v float32) *Mask {
	return &Mask{values: &surface.Mask{}, outside: level(v), scale: 1}
}

// Coarse returns m read as a mask derived at 1/scale of the device
// resolution: its values count in squares of scale × scale pixels of a
// device that the device the mask is read on is part of, the squares
// counted from that device's corner, and the value at a pixel interpolates
// bilinearly between the values around its centre. read is the pixel of
// that device the mask's (0, 0) is read at, and values the square m's
// origin counts from. Counted so, a part of a page reads the values the
// whole page reads. A scale below 2 returns m.
func (m *Mask) Coarse(scale int, read, values image.Point) *Mask {
	if scale < 2 {
		return m
	}
	c := *m
	c.scale = scale
	c.read = read
	c.origin = m.origin.Add(values)
	return &c
}

// At returns the mask's value at device pixel (x, y).
func (m *Mask) At(x, y int) float32 {
	if m.scale > 1 {
		return m.coarseAt(x, y)
	}
	x, y = x-m.origin.X, y-m.origin.Y
	if x < 0 || y < 0 || x >= m.values.Width || y >= m.values.Height {
		return m.outside
	}
	return m.values.A[y*m.values.Width+x]
}

// row returns the values m holds along device row y, and the device x of the
// first: m.At(x, y) is values[x-x0] wherever that indexes them. It returns none
// for a coarse mask, which reads between its values, and off the mask's rows.
func (m *Mask) row(y int) (values []float32, x0 int) {
	y -= m.origin.Y
	if m.scale > 1 || y < 0 || y >= m.values.Height {
		return nil, 0
	}
	return m.values.A[y*m.values.Width:][:m.values.Width], m.origin.X // fits int: a row of A, checked above
}

// coarseAt returns the value of a coarse mask at device pixel (x, y): the
// bilinear interpolation of the four values nearest the pixel's centre, the
// nearest values along an edge, and outside past the values' extent.
func (m *Mask) coarseAt(x, y int) float32 {
	s := float64(m.scale)
	u := (float64(x+m.read.X)+0.5)/s - float64(m.origin.X)
	v := (float64(y+m.read.Y)+0.5)/s - float64(m.origin.Y)
	w, h := m.values.Width, m.values.Height
	if u < 0 || v < 0 || u >= float64(w) || v >= float64(h) {
		return m.outside
	}
	// Each value sits at the centre of its square.
	u, v = u-0.5, v-0.5
	fx, fy := math.Floor(u), math.Floor(v)
	tx, ty := float32(u-fx), float32(v-fy)
	x0, y0 := int(fx), int(fy)
	x1, y1 := min(x0+1, w-1), min(y0+1, h-1)
	x0, y0 = max(x0, 0), max(y0, 0)
	a := m.values.A
	top := a[y0*w+x0] + float32((a[y0*w+x1]-a[y0*w+x0])*tx)
	bottom := a[y1*w+x0] + float32((a[y1*w+x1]-a[y1*w+x0])*tx)
	return top + float32((bottom-top)*ty)
}

// Pixels returns how many pixels the mask holds values for.
func (m *Mask) Pixels() int64 {
	return int64(m.values.Width) * int64(m.values.Height)
}

// AlphaMask derives a soft mask of /S /Alpha from the rendered group g (ISO
// 32000-1, 11.5.2): the group alpha αgn, the backdrop factored out, through
// the transfer function tr (nil for /Identity). Outside the group's bounds,
// the mask is tr(0) (11.6.5.2). Its values cover the pixels painted in the
// group and are refused beyond maxPixels with [surface.ErrTooLarge]. A tr
// that is not one input to one output, or that fails to evaluate, returns
// [ErrTransfer].
func AlphaMask(ctx context.Context, g *Group, tr *function.Function, maxPixels int64) (*Mask, error) {
	t, err := newTransfer(tr)
	if err != nil {
		return nil, err
	}
	return deriveMask(ctx, g, maxPixels, t.apply(0), func(values []float32, i int) {
		for j := range values {
			values[j] = t.apply(g.alphaAt(i + j))
		}
	})
}

// LuminosityMask derives a soft mask of /S /Luminosity from the rendered
// group g (ISO 32000-1, 11.5.3): the group composited over a fully opaque
// backdrop of colour bc, the /BC entry as components of the group's blending
// colour space, then reduced to luminosity and passed through the transfer
// function tr (nil for /Identity). Outside the group's bounds the mask is
// tr(Y(bc)) (11.6.5.2). Its values cover the pixels painted in the group and
// are refused beyond maxPixels with [surface.ErrTooLarge]. A tr that is not
// one input to one output, or that fails to evaluate, returns [ErrTransfer].
//
// A non-isolated g is built over [Opaque](bc), so its elements blend with
// the backdrop the mask defines. The luminosity of an RGB group is the
// DeviceRGB formula of 11.5.3, Y = 0.30 R + 0.59 G + 0.11 B, applied to the
// sRGB blending space. A CMYK group's is that of the colour's sRGB. A grey
// group's is its grey, unless its converter reads a profile
// ([ProfiledConverter]): it is then that of the colour's sRGB too.
func LuminosityMask(ctx context.Context, g *Group, bc Components, tr *function.Function, maxPixels int64) (*Mask, error) {
	t, err := newTransfer(tr)
	if err != nil {
		return nil, err
	}
	b := g.space.store(bc)
	return deriveMask(ctx, g, maxPixels, t.apply(g.space.luminosity(b)), func(values []float32, i int) {
		for j := range values {
			c, a := g.result(i + j)
			// 11.5.3: C = (1 - αg)·C0 + αg·Cg, a weighted sum that holds in the
			// complemented form of a subtractive space too.
			var mixed Components
			for k := range g.n {
				mixed[k] = float32((1-a)*b[k]) + float32(a*c[k])
			}
			values[j] = t.apply(g.space.luminosity(mixed))
		}
	})
}

// deriveMask returns the mask holding what fill sets at every pixel painted in
// the group, a row at a time, values[j] that of the group-local index i+j, and
// outside elsewhere, which is the value of a pixel nothing was painted on: a
// mask costs what it paints, not the page its group spans. A pixel more on each
// side holds outside too, so a coarse reading between two pixels
// ([Mask.Coarse]) ends on it.
func deriveMask(ctx context.Context, g *Group, maxPixels int64, outside float32, fill func(values []float32, i int)) (*Mask, error) {
	area := g.touched.Inset(-1).Intersect(g.bounds)
	if g.touched.Empty() {
		area = image.Rectangle{Min: g.bounds.Min, Max: g.bounds.Min.Add(image.Pt(1, 1))}
	}
	m, err := surface.NewMask(area.Dx(), area.Dy(), maxPixels)
	if err != nil {
		return nil, fmt.Errorf("allocating soft mask: %w", err)
	}
	w := area.Dx()
	for y := area.Min.Y; y < area.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("deriving soft mask: %w", err)
		}
		fill(m.A[(y-area.Min.Y)*w:][:w], g.index(area.Min.X, y))
	}
	return NewMask(m, area.Min, outside), nil
}
