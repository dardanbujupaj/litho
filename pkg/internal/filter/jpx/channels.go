package jpx

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// Enumerated colour spaces, T.800 Table I.10. ISO/IEC 15444-2, Table M.25
// adds the others, which ISO 32000-1, 7.4.9 admits in a PDF.
const (
	ColourCMYK      = 12
	ColourCIELab    = 14
	ColourSRGB      = 16
	ColourGreyscale = 17
	ColourSYCC      = 18
	ColourCIEJab    = 19
	ColourESRGB     = 20
	ColourROMMRGB   = 21
	ColourESYCC     = 24
)

// Colour is one colour specification of the image (T.800, I.5.3.3).
type Colour struct {
	// Enumerated is the EnumCS of an enumerated specification, and 0
	// otherwise.
	Enumerated int
	// ICC is the profile of an ICC specification, and nil otherwise. It
	// aliases the bytes the image was read from.
	ICC []byte
	// Lab holds the parameters of an enumerated CIELab specification, and is
	// nil otherwise. Specifications may share it: it must not be modified.
	Lab *LabParams
}

// LabParams are the EP fields of an enumerated CIELab colour specification
// (ISO/IEC 15444-2, M.11.7.4.1): the range and offset of L*, a* and b*, and
// the illuminant. A box that carries no EP fields takes the defaults of
// ITU-T T.42, which [DefaultLab] fills in.
type LabParams struct {
	// Range and Offset are RL, RA, RB and OL, OA, OB. A sample v of a p-bit
	// channel stands for Range * (v - Offset) / (2^p - 1).
	Range, Offset [3]float64
	// Illuminant is IL: 0x00443530 ("D50") or another four-byte code.
	Illuminant uint32
	// Default marks a box without EP fields, whose offsets depend on each
	// channel's depth.
	Default bool
}

// IlluminantD50 and IlluminantD65 are the IL codes of CIE illuminants D50 and
// D65 (ISO/IEC 15444-2, M.11.7.4.1).
const (
	IlluminantD50 = 0x00443530
	IlluminantD65 = 0x00443635
)

// DefaultLab returns the parameters of a CIELab specification without EP
// fields, for channels of the given depths: L* from 0 to 100, a* from -85 to
// 85 and b* from -75 to 125 under D50, the defaults of ITU-T T.42 that
// ISO/IEC 15444-2, M.11.7.4.1 takes.
func DefaultLab(depths [3]int) LabParams {
	pow := func(n int) float64 { return float64(int64(1) << max(n, 0)) }
	return LabParams{
		Range:      [3]float64{100, 170, 200},
		Offset:     [3]float64{0, pow(depths[1] - 1), pow(depths[2]-2) + pow(depths[2]-3)},
		Illuminant: IlluminantD50,
	}
}

// rankColours reads the Colour Specification boxes of header, the contents of
// a JP2 Header box whose box headers are sound, in the order ISO 32000-1,
// 7.4.9 has a PDF reader try them: highest precedence first, then best
// approximation, 1 being accurate and 4 poor (ISO/IEC 15444-2, M.11.7.2), and
// file order among equals. A JP2 file sets both fields to 0 (T.800, I.5.3.3),
// which keeps its boxes in file order, the first being the one a JP2 reader
// uses (I.3.3).
//
// It counts the boxes of each rank, then puts each in its place: a box may
// take 11 bytes, and a list of them to sort many times that.
func rankColours(header []byte) ([]Colour, error) {
	var at [precedences * approximationRanks]int
	total := 0
	for b := range eachBox(header) { //nolint:errcheck // The caller has checked the box headers: no error comes.
		if b.Type != BoxColour {
			continue
		}
		c, ok, err := readColour(b.Body)
		if err != nil {
			return nil, err
		}
		if ok {
			at[c.rank()]++
			total++
		}
	}
	if total == 0 {
		return nil, nil
	}
	next := 0
	for rank, n := range at {
		at[rank] = next
		next += n
	}
	colours := make([]Colour, total)
	for b := range eachBox(header) { //nolint:errcheck // As above.
		if b.Type != BoxColour {
			continue
		}
		c, ok, _ := readColour(b.Body) //nolint:errcheck // Read once already.
		if !ok {
			continue
		}
		rank := c.rank()
		colour := &colours[at[rank]]
		at[rank]++
		if c.Method != methodEnumerated {
			colour.ICC = c.Params
			continue
		}
		colour.Enumerated = intconv.Clamp(c.EnumCS)
		if c.EnumCS == ColourCIELab {
			colour.Lab = readLabEP(c.Params[4:])
		}
	}
	return colours, nil
}

// precedences and approximationRanks are the values PREC, a signed byte, and
// [approximationRank] take.
const (
	precedences        = 256
	approximationRanks = 5
)

// rank returns the place of c's PREC and APPROX in the order of
// [rankColours], from 0.
func (c ColourSpec) rank() int {
	return (127-c.Precedence)*approximationRanks + approximationRank(c.Approximation) - 1
}

// approximationRank orders APPROX values best first. The JP2 value 0 and the
// reserved values state no approximation and rank after every stated one.
func approximationRank(approx int) int {
	if approx >= 1 && approx <= 4 {
		return approx
	}
	return approximationRanks
}

// Channel types, T.800 Table I.16.
const (
	ChannelColour        = 0
	ChannelOpacity       = 1
	ChannelPremultiplied = 2
	// ChannelUnspecified is the type, and the association, of a channel
	// whose Channel Definition box says nothing of it.
	ChannelUnspecified = 0xFFFF
)

// Channel is one channel of the image (T.800, I.5.3.5 and I.5.3.6): samples
// taken from a codestream component, directly or through a palette column,
// and what they mean.
type Channel struct {
	Component int
	// PaletteColumn is the palette column the component's values index, or
	// -1 for a channel that uses the component's samples directly.
	PaletteColumn int
	// Kind is a channel type, and Association the colour the channel
	// carries, counted from 1 in the order of Table I.18, 0 for the image as
	// a whole.
	Kind, Association int
}

// Channels returns the channels of the image: those the Component Mapping box
// defines, or one per component without it (T.800, I.5.3.5). The Channel
// Definition box types them; without one, every channel is a colour channel
// and channel i carries colour i + 1 (I.5.3.6). A channel described twice
// keeps its first description. A mapping or definition that names a component,
// palette column or channel the image lacks fails with [ErrMalformed].
func (img *Image) Channels() ([]Channel, error) {
	h := img.header
	var chs []Channel
	if h == nil || h.mapping == nil {
		for c := range img.Components {
			chs = append(chs, Channel{Component: c, PaletteColumn: -1})
		}
	} else {
		for i, m := range h.mapping {
			if m.component >= len(img.Components) {
				return nil, fmt.Errorf("%w: channel %d maps component %d of %d", ErrMalformed, i, m.component, len(img.Components))
			}
			ch := Channel{Component: m.component, PaletteColumn: -1}
			if m.viaPalette {
				if h.palette == nil || m.column >= len(h.palette.columns) {
					return nil, fmt.Errorf("%w: channel %d looks up a palette column the file lacks", ErrMalformed, i)
				}
				ch.PaletteColumn = m.column
			}
			chs = append(chs, ch)
		}
	}
	if h == nil || h.channels == nil {
		for i := range chs {
			chs[i].Kind, chs[i].Association = ChannelColour, i+1
		}
		return chs, nil
	}
	for i := range chs {
		chs[i].Kind, chs[i].Association = ChannelUnspecified, ChannelUnspecified
	}
	described := make([]bool, len(chs))
	for _, d := range h.channels {
		if d.channel >= len(chs) {
			return nil, fmt.Errorf("%w: definition of channel %d of %d", ErrMalformed, d.channel, len(chs))
		}
		if described[d.channel] {
			continue
		}
		described[d.channel] = true
		chs[d.channel].Kind, chs[d.channel].Association = d.kind, d.association
	}
	return chs, nil
}

// Signed reports whether the values channel ch carries are signed: its
// palette column's when it looks one up, else its component's, and false for a
// channel the image does not hold.
func (img *Image) Signed(ch Channel) bool {
	if ch.Component < 0 || ch.Component >= len(img.Components) {
		return false
	}
	if ch.PaletteColumn < 0 {
		return img.Components[ch.Component].Signed
	}
	if img.header == nil || img.header.palette == nil || ch.PaletteColumn >= len(img.header.palette.columns) {
		return false
	}
	return img.header.palette.columns[ch.PaletteColumn].signed
}

// Depth returns the bit depth of the values channel ch carries: its palette
// column's when it looks one up, else its component's, and 0 for a channel
// the image does not hold.
func (img *Image) Depth(ch Channel) int {
	if ch.Component < 0 || ch.Component >= len(img.Components) {
		return 0
	}
	if ch.PaletteColumn < 0 {
		return img.Components[ch.Component].Precision
	}
	if img.header == nil || img.header.palette == nil || ch.PaletteColumn >= len(img.header.palette.columns) {
		return 0
	}
	return img.header.palette.columns[ch.PaletteColumn].precision
}

// DefaultSize returns the default image dimensions (T.800, I.5.3.1.1): the
// image area divided by M, the greatest common divisor of every component's
// sample separation.
func (img *Image) DefaultSize() (int, int) {
	m := img.gridStep()
	return ceilDiv(img.x1, m) - ceilDiv(img.x0, m), ceilDiv(img.y1, m) - ceilDiv(img.y0, m)
}

// gridStep returns M of T.800, Equation (I-1).
func (img *Image) gridStep() int {
	m := 0
	for _, c := range img.Components {
		m = gcd(gcd(m, c.DX), c.DY)
	}
	return m
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// Render decodes the image's samples and returns the channels chs on the
// default image grid (T.800, I.5.3.1.1), pixel by pixel in rows, one byte per
// channel per pixel in the order of chs. Each grid point takes the sample of
// its channel's component whose separation cell covers it, and conv turns that
// sample, of the given depth and signedness, into the byte; a channel that
// looks up a palette column hands conv the entry the sample indexes, at the
// column's depth (I.5.3.4). conv must be a pure function of its arguments:
// Render may call it once for a value and reuse the answer, or call it for a
// value no sample takes. It may be called from several goroutines at once, as
// tiles decode on several workers.
//
// Render holds the samples of the tiles it decodes at once, one tile or
// tiles of [maxTileSamplesInFlight] samples in all, where [Decode] holds
// every component's.
//
// A grid past the cap [Describe] was given fails with [ErrTooLarge] before any
// sample is decoded. Channels or data Render cannot decode fail with
// [ErrMalformed], [ErrUnsupported] or [ErrLimit]. Cancelling ctx stops the
// decoding with its error.
//
// Render says nothing of coded data the image lacks: [Image.RenderChecked]
// does.
func (img *Image) Render(ctx context.Context, chs []Channel, conv func(v int32, precision int, signed bool) byte) ([]byte, error) {
	out, err := img.RenderChecked(ctx, chs, conv)
	if errors.Is(err, ErrPartial) {
		return out, nil
	}
	return out, err
}

// RenderChecked is [Image.Render], except that samples decoded without all of
// their coded data come back with an error wrapping [ErrPartial]: a caller can
// then tell them from a whole image. A tile's missing packets leave its
// samples coarser than the image coded them, or at the middle of their range,
// and a missing tile leaves zero bytes. Any other error comes without samples.
func (img *Image) RenderChecked(ctx context.Context, chs []Channel, conv func(v int32, precision int, signed bool) byte) ([]byte, error) {
	if err := img.checkChannels(chs); err != nil {
		return nil, err
	}
	w, h := img.DefaultSize()
	n := len(chs)
	out := make([]byte, w*h*n) // fits int: w*h*n <= maxSamples (4*MaxImagePixels <= MaxInt), checkChannels
	// The grids, tables and channel lists are made before any tile is
	// decoded: tiles may be emitted at once, from several workers.
	grids := make([]*componentGrid, len(img.Components))
	mine := make([][]int, len(img.Components))
	convs := make([]converter, n)
	for i, ch := range chs {
		c := ch.Component
		mine[c] = append(mine[c], i)
		convs[i] = img.converter(ch, w*h, conv)
		if grids[c] == nil {
			grids[c] = img.grid(c)
		}
	}
	partial, err := img.decodeTiles(ctx, func(c int, tc *tileComponent) error {
		if len(mine[c]) == 0 {
			return nil
		}
		return img.renderTile(ctx, out, convs, mine[c], grids[c], c, tc, conv)
	})
	if err != nil {
		return nil, err
	}
	if partial > 0 {
		return out, fmt.Errorf("%w: %d of %d tiles", ErrPartial, partial, len(img.cs.tiles))
	}
	return out, nil
}

// checkChannels refuses what [Image.Render] refuses of chs before it decodes a
// sample: no channel, a grid past the image's cap, a channel that maps a
// component or palette column the image lacks, and a palette column deeper
// than the samples it holds.
func (img *Image) checkChannels(chs []Channel) error {
	w, h := img.DefaultSize()
	n := len(chs)
	if n == 0 {
		return fmt.Errorf("%w: no channel to render", ErrMalformed)
	}
	if limit := img.maxSamples; int64(w) > limit || int64(h) > limit || int64(w)*int64(h) > limit/int64(n) {
		return fmt.Errorf("%w: %dx%d grid points of %d channels", ErrTooLarge, w, h, n)
	}
	for i, ch := range chs {
		if ch.Component < 0 || ch.Component >= len(img.Components) {
			return fmt.Errorf("%w: channel %d maps component %d of %d", ErrMalformed, i, ch.Component, len(img.Components))
		}
		if ch.PaletteColumn >= 0 {
			if img.header == nil || img.header.palette == nil || ch.PaletteColumn >= len(img.header.palette.columns) {
				return fmt.Errorf("%w: channel %d looks up a palette column the file lacks", ErrMalformed, i)
			}
			if col := img.header.palette.columns[ch.PaletteColumn]; col.precision > maxSampleBits {
				return fmt.Errorf("%w: palette column of %d bits", ErrUnsupported, col.precision)
			}
		}
	}
	return nil
}

// componentGrid maps the default grid onto one component: grid point (u, v)
// is covered by the component sample in column cols.sample(u) and row
// rows.sample(v).
type componentGrid struct {
	cols, rows gridAxis
}

// gridAxis maps the n points of one side of the default grid onto the samples
// of a component, without going back.
type gridAxis struct {
	n int
	// at holds the sample of each point, and is nil when point u takes sample
	// u: a long side then costs no memory.
	at []int
}

// sample returns the sample that covers point u.
func (a gridAxis) sample(u int) int {
	if a.at == nil {
		return u
	}
	return a.at[u]
}

// firstAtLeast returns the first point whose sample is at least x, or a.n.
func (a gridAxis) firstAtLeast(x int) int {
	if a.at == nil {
		return min(max(x, 0), a.n)
	}
	i, _ := slices.BinarySearch(a.at, x)
	return i
}

// grid returns the componentGrid of component c.
func (img *Image) grid(c int) *componentGrid {
	comp := img.Components[c]
	m := img.gridStep()
	w, h := img.DefaultSize()
	gx0, gy0 := ceilDiv(img.x0, m), ceilDiv(img.y0, m)
	g := &componentGrid{cols: gridAxis{n: w}, rows: gridAxis{n: h}}
	// A separation of m gives every point its own sample: (gx0+u)*m/m - x0
	// is u, as x0 is gx0 (B-1).
	if comp.DX != m {
		g.cols.at = make([]int, w)
		for u := range g.cols.at {
			g.cols.at[u] = min(max((gx0+u)*m/comp.DX-comp.x0, 0), comp.Width-1)
		}
	}
	if comp.DY != m {
		g.rows.at = make([]int, h)
		for v := range g.rows.at {
			g.rows.at[v] = min(max((gy0+v)*m/comp.DY-comp.y0, 0), comp.Height-1)
		}
	}
	return g
}

// maxTableBits is the deepest component whose conv answers [Image.Render]
// tables: 64 KiB a channel. Deeper ones take a call for each grid point.
const maxTableBits = 16

// converter turns the samples of one channel into its bytes.
type converter struct {
	// column holds the palette column the samples index, and is nil for a
	// channel that uses the samples themselves.
	column []int64
	// precision and signed are those of the values conv is handed: the
	// column's or the component's.
	precision int
	signed    bool
	// table[s-first] is the byte of sample s. It is nil for a channel whose
	// samples or entries take more values than there are grid points, or than
	// maxTableBits allows: conv is then called for each grid point.
	table []byte
	first int32
}

// converter returns the converter of channel ch, which checkChannels has
// passed, over a grid of the given points. A table holds no more bytes than
// the channel does in the output.
func (img *Image) converter(ch Channel, points int, conv func(int32, int, bool) byte) converter {
	comp := &img.Components[ch.Component]
	k := converter{precision: comp.Precision, signed: comp.Signed}
	values := 0
	if ch.PaletteColumn >= 0 {
		col := img.header.palette.columns[ch.PaletteColumn]
		k = converter{column: col.values, precision: col.precision, signed: col.signed}
		values = len(col.values)
	} else if comp.Precision <= maxTableBits {
		k.first = int32(comp.sampler().lo) //nolint:gosec // at most maxTableBits bits.
		values = 1 << comp.Precision
	}
	if values == 0 || values > points {
		return k
	}
	k.table = make([]byte, values)
	for i := range k.table {
		v := k.first + int32(i) //nolint:gosec // i < 1<<maxTableBits or the palette's entries.
		if k.column != nil {
			v = int32(k.column[i]) //nolint:gosec // col.precision <= maxSampleBits = 31.
		}
		k.table[i] = conv(v, k.precision, k.signed)
	}
	return k
}

// renderTile writes the channels mine, all of component c, for the grid
// points whose samples tile-component tc holds.
func (img *Image) renderTile(ctx context.Context, out []byte, convs []converter, mine []int, g *componentGrid, c int, tc *tileComponent, conv func(int32, int, bool) byte) error {
	comp := &img.Components[c]
	s := comp.sampler()
	// The grid points tc covers form a rectangle: the maps are monotonic.
	ua := g.cols.firstAtLeast(tc.x0 - comp.x0)
	ub := g.cols.firstAtLeast(tc.x1 - comp.x0)
	va := g.rows.firstAtLeast(tc.y0 - comp.y0)
	vb := g.rows.firstAtLeast(tc.y1 - comp.y0)
	w, n := g.cols.n, len(convs)
	// The coefficients of a row become samples by runs of this buffer.
	var run [512]int32
	for v := va; v < vb; v++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Column u of the grid is coefficient row+g.cols.sample(u).
		row := (g.rows.sample(v)+comp.y0-tc.y0)*tc.coeffs.stride + comp.x0 - tc.x0
		for u := ua; u < ub; {
			// The points from u to end take the samples of one run, which
			// starts at column first of the component.
			first := g.cols.sample(u)
			samples := run[:min(len(run), g.cols.sample(ub-1)+1-first)]
			s.row(samples, &tc.coeffs, row+first)
			end := g.cols.firstAtLeast(first + len(samples))
			// The channels of a component share its samples, so the first
			// bad palette index is the same whichever channel meets it.
			for _, i := range mine {
				k := convs[i]
				at := (v*w+u)*n + i
				for x := u; x < end; x, at = x+1, at+n {
					sample := samples[g.cols.sample(x)-first]
					if k.column != nil && (sample < 0 || int(sample) >= len(k.column)) {
						return fmt.Errorf("%w: palette index %d of %d entries", ErrMalformed, sample, len(k.column))
					}
					switch {
					case k.table != nil:
						out[at] = k.table[sample-k.first]
					case k.column != nil:
						out[at] = conv(int32(k.column[sample]), k.precision, k.signed) //nolint:gosec // col.precision <= maxSampleBits = 31.
					default:
						out[at] = conv(sample, k.precision, k.signed)
					}
				}
			}
			u = end
		}
	}
	return nil
}
