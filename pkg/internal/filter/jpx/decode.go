package jpx

import (
	"context"
	"fmt"
	"math"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// DefaultMaxSamples bounds the samples an image holds, summed over its
// components, and the values one Render call returns, one per channel per grid
// point, under the default image budget. It is an anti-DoS guard, not
// spec-mandated: a codestream of a few hundred bytes can describe a huge flat
// image, or components so unevenly subsampled that the default grid dwarfs
// them, and every sample costs decoding time.
//
// The cap is four samples a pixel of [limits.DefaultMaxImagePixels], as the
// DCT decoder's is: the image budget is the bound models.Limits documents for a
// codestream whatever its dictionary declares, and the image decoder reads up
// to four bytes a pixel of it, so the codec refuses no image of up to four
// components the budget admits. [Describe] and [Decode] take the cap scaled
// with the document's image budget (limits.ScaleImageCap).
//
// The JPXDecode filter renders tile by tile ([Image.Render]): the tile being
// decoded holds four bytes of wavelet coefficients a sample, and the output one
// byte a sample, so a single-tile image, the worst case, costs about five bytes
// a sample. At the default budget the cap admits 400 million samples, about
// 2 GB. The code-block and tag-tree state of the code-blocks [maxCodeBlocks]
// admits, about a hundred bytes each, adds at most about 0.4 GB, so one image
// stays under 2.5 GB. [Decode], which keeps every component's samples, four
// bytes each, on top of the tile's, takes about twice that; litho decodes
// through Render. A caller with less memory lowers the image budget, and this
// cap with it.
//
// # Corpus evidence
//
//   - All corpora: the largest image decoded, 6642x5338 in three components,
//     holds 106 million samples.
//   - probe, jpx: a generated 10000 x 10000 single-tile codestream of four
//     components renders at a peak of 1.9 GB of heap and 2.0 GB resident.
const DefaultMaxSamples = samplesPerBudgetPixel * limits.DefaultMaxImagePixels

// samplesPerBudgetPixel is the samples a pixel of the image budget
// [DefaultMaxSamples] provides for: four, the RGBA and CMYK worst case of the
// image decoder.
const samplesPerBudgetPixel = 4

// maxSampleBits is the deepest component this package returns: samples are
// int32. It is an implementation limit, not spec-mandated; T.800, Table A.11
// allows 38 bits.
//
// # Corpus evidence
//
//   - All corpora: no component is deeper than 16 bits.
const maxSampleBits = 31

// Image is a JPEG 2000 image: one sample plane per codestream component, with
// what its JP2 header says of them. It is safe for concurrent use while its
// fields are not changed.
type Image struct {
	Components []Component
	// Colours holds the colour specifications of the JP2 header in the order
	// a reader tries them, most preferred first, and none for a bare
	// codestream or a header whose methods are all unknown.
	Colours []Colour
	header  *fileHeader
	cs      *codestream
	// cut reports data that stops before its codestream does.
	cut bool
	// x0, y0, x1 and y1 bound the image area on the reference grid (B.2).
	x0, y0, x1, y1 int
	// maxSamples is the cap [Describe] was given, which [Image.Render]
	// applies to its grid too.
	maxSamples int64
}

// Cut reports whether the data stops before the codestream's end: in a
// tile-part, before the EOC marker (T.800, A.4.4), or before the end of the box
// that holds it. The samples may be whole all the same, which
// [Image.RenderChecked] tells.
func (img *Image) Cut() bool {
	return img.cut
}

// Component is one decoded component (T.800, B.2): Width x Height samples in
// row-major order, each Precision bits deep and signed when Signed is set.
// DX and DY are its sample separation on the reference grid.
type Component struct {
	Width, Height int
	Precision     int
	Signed        bool
	DX, DY        int
	Samples       []int32
	// x0 and y0 place the component on its sample grid (B-1).
	x0, y0 int
}

// Decode decodes a JP2 file, or a bare codestream, and returns its image with
// every component's samples. maxSamples caps them as [Describe] says. It fails
// with the errors of Describe, those of the coded data, which wrap the same
// sentinels, or that of ctx. The image keeps slices of data, as that of
// Describe does.
//
// Decode is safe for concurrent use: it keeps no state between calls.
func Decode(ctx context.Context, data []byte, maxSamples int64) (*Image, error) {
	img, err := Describe(data, maxSamples)
	if err != nil {
		return nil, err
	}
	for i := range img.Components {
		c := &img.Components[i]
		c.Samples = make([]int32, c.Width*c.Height) // fits int: w*h <= maxSamples (<= MaxInt), checked by newImage
	}
	_, err = img.decodeTiles(ctx, func(c int, tc *tileComponent) error {
		img.Components[c].place(tc)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return img, nil
}

// Describe reads a JP2 file, or a bare codestream, without decoding its
// samples. The image it returns has components whose Samples are nil, and the
// colour specification and channels [Decode] would give; [Image.Render]
// decodes it. The image keeps slices of data, which must not change while it
// is in use.
//
// maxSamples caps the samples of the image, summed over its components, and
// the values [Image.Render] returns; [DefaultMaxSamples] is the cap of the
// default image budget. An image past it fails with [ErrLimit] before any
// sample is allocated.
//
// Malformed data fails with [ErrMalformed], and a construct this package does
// not implement with [ErrUnsupported].
func Describe(data []byte, maxSamples int64) (*Image, error) {
	stream, hdr, cut, err := readFile(data)
	if err != nil {
		return nil, err
	}
	cs, err := parseCodestream(stream)
	if err != nil {
		return nil, err
	}
	img, err := newImage(cs, maxSamples)
	if err != nil {
		return nil, err
	}
	img.header, img.cs, img.cut = hdr, cs, cut || cs.cut
	if hdr != nil {
		img.Colours = hdr.colours
	}
	return img, nil
}

// newImage lays out the components of the image area (T.800, B-1 and B-2),
// checking their samples against maxSamples before any are allocated.
func newImage(cs *codestream, maxSamples int64) (*Image, error) {
	img := &Image{Components: make([]Component, len(cs.components)), x0: cs.x0, y0: cs.y0, x1: cs.x1, y1: cs.y1, maxSamples: maxSamples}
	var total int64
	for i, comp := range cs.components {
		if comp.precision > maxSampleBits {
			return nil, fmt.Errorf("%w: component %d is %d bits deep", ErrUnsupported, i, comp.precision)
		}
		c := &img.Components[i]
		c.Precision, c.Signed, c.DX, c.DY = comp.precision, comp.signed, comp.dx, comp.dy
		c.x0, c.y0 = ceilDiv(cs.x0, comp.dx), ceilDiv(cs.y0, comp.dy)
		c.Width, c.Height = ceilDiv(cs.x1, comp.dx)-c.x0, ceilDiv(cs.y1, comp.dy)-c.y0
		w, h := int64(c.Width), int64(c.Height)
		// Divided, not multiplied: a raised cap admits sides whose product
		// wraps an int64.
		if w > maxSamples || h > maxSamples || (h > 0 && w > (maxSamples-total)/h) {
			return nil, fmt.Errorf("%w: image of more than %d samples", ErrTooLarge, maxSamples)
		}
		total += w * h
	}
	return img, nil
}

// decodeTiles decodes the image's tiles and hands each reconstructed
// tile-component to emit, with the index of its component. A tile's
// coefficients are released once emitted. Tiles are coded independently of
// one another (T.800, B.3), so an image of several tiles large enough to share
// decodes them on several workers (see [Image.tileShare]), a tile on one
// worker each; emit must then accept tiles in any order and at once. The error
// is that of the first tile in tile order that fails, as in the serial loop.
//
// partial counts the tiles that decoded without all of their coded data (see
// [ErrPartial]), those no tile-part carries among them.
func (img *Image) decodeTiles(ctx context.Context, emit func(c int, tc *tileComponent) error) (partial int, err error) {
	if tiles, starts, nw := img.tileShare(); nw > 1 {
		var short atomic.Int64
		err := forEach(ctx, len(tiles), nw, func(_, i int) error {
			t := tiles[i]
			whole, err := decodeTile(ctx, img.cs, t, img.newBlockBudget(starts[i]), emit)
			if err != nil {
				return fmt.Errorf("tile %d: %w", t.index, err)
			}
			if !whole {
				short.Add(1)
			}
			return nil
		})
		return len(img.cs.tiles) - len(tiles) + int(short.Load()), err // fits int: at most maxTiles
	}
	budget := img.newBlockBudget(0)
	for _, t := range img.cs.tiles {
		if t == nil {
			partial++
			continue
		}
		if err := ctx.Err(); err != nil {
			return partial, err
		}
		whole, err := decodeTile(ctx, img.cs, t, budget, emit)
		if err != nil {
			return partial, fmt.Errorf("tile %d: %w", t.index, err)
		}
		if !whole {
			partial++
		}
	}
	return partial, nil
}

// maxTileSamplesInFlight bounds the coefficients of the tiles decoded at once
// on several workers, 8 MiB of four-byte coefficients: an image of larger
// tiles decodes them in turn, one tile held at a time, each shared among
// workers by its code-blocks and lines. It is a memory guard, not
// spec-mandated.
//
// # Corpus evidence
//
//   - pdfjs issue17061.pdf: at 8 MiB, seven of its 300 x 300 tiles of three
//     components decode at once, and its peak resident memory, three runs
//     each at GOGC=10, was 168 to 185 MiB, against 182 to 210 MiB at 16 MiB
//     and 152 to 177 MiB a tile at a time, in the same time as at 16 MiB.
const maxTileSamplesInFlight = 1 << 21

// tileShare returns the tiles of the image, the code-block budget used before
// each, and how many workers decode them at once: 1, with no tile listed, for
// an image of one tile or of too few samples to share (see
// [minSamplesPerWorker]), and 1 for one whose tiles [maxTileSamplesInFlight]
// keeps in turn. The budget of each tile is counted as the serial loop counts
// it, tile by tile in order, by laying the tiles out without allocating their
// code-blocks; an image whose layout fails there decodes serially, so that it
// fails as the serial loop does.
func (img *Image) tileShare() (tiles []*tile, starts []int, nw int) {
	var samples int64
	for _, c := range img.Components {
		samples += int64(c.Width) * int64(c.Height)
	}
	if len(img.cs.tiles) < 2 || workersFor(len(img.cs.tiles), samples) < 2 {
		return nil, nil, 1
	}
	budget := img.newBlockBudget(0)
	var largest int64
	for _, t := range img.cs.tiles {
		if t == nil {
			continue
		}
		start := budget.used
		d, err := img.cs.resolveTile(t, budget, false)
		if err != nil {
			return nil, nil, 1
		}
		var n int64
		for _, tc := range d.comps {
			n += int64(tc.x1-tc.x0) * int64(tc.y1-tc.y0)
		}
		largest = max(largest, n)
		tiles, starts = append(tiles, t), append(starts, start)
	}
	nw = workersFor(len(tiles), samples)
	if largest > 0 {
		nw = min(nw, max(1, intconv.Clamp(maxTileSamplesInFlight/largest)))
	}
	return tiles, starts, nw
}

// decodeTile decodes one tile and hands its components to emit. whole is false
// for a tile whose coded data falls short: it ends before the last packet, or
// a code-block's segmentation symbols show corrupt data (T.800, D.5).
func decodeTile(ctx context.Context, cs *codestream, t *tile, budget *blockBudget, emit func(c int, tc *tileComponent) error) (whole bool, err error) {
	d, err := cs.newTileDecoder(t, budget)
	if err != nil {
		return false, err
	}
	if err := d.decodePackets(ctx, cs); err != nil {
		return false, err
	}
	if err := d.decodeBlocks(ctx, cs); err != nil {
		return false, err
	}
	for c := range d.comps {
		if err := d.comps[c].inverseTransform(ctx); err != nil {
			return false, err
		}
	}
	if d.transformed {
		if err := inverseMCT(cs, d); err != nil {
			return false, err
		}
	}
	for c := range d.comps {
		if err := emit(c, &d.comps[c]); err != nil {
			return false, err
		}
		d.comps[c].coeffs = plane{}
	}
	return !d.truncated && !d.corrupt, nil
}

// inverseMCT undoes the multiple component transformation on components 0, 1
// and 2: the RCT on the reversible path (T.800, G.2.2), the ICT on the
// irreversible one (G.3.2).
func inverseMCT(cs *codestream, d *tileDecoder) error {
	if err := checkMCT(cs, d); err != nil {
		return err
	}
	rev := d.comps[0].style.reversible
	p0, p1, p2 := &d.comps[0].coeffs, &d.comps[1].coeffs, &d.comps[2].coeffs
	// The three planes are cut to one length, so that the loops check no index.
	if rev {
		c0 := p0.ints
		c1, c2 := p1.ints[:len(c0)], p2.ints[:len(c0)]
		for i, y0 := range c0 {
			y1, y2 := c1[i], c2[i]
			i1 := y0 - (y2+y1)>>2
			c0[i], c1[i], c2[i] = y2+i1, i1, y1+i1
		}
		return nil
	}
	c0 := p0.floats
	c1, c2 := p1.floats[:len(c0)], p2.floats[:len(c0)]
	for i, y0 := range c0 {
		y1, y2 := c1[i], c2[i]
		c0[i] = y0 + float32(1.402*y2)
		c1[i] = y0 - float32(0.34413*y1) - float32(0.71414*y2)
		c2[i] = y0 + float32(1.772*y1)
	}
	return nil
}

// checkMCT refuses the multiple component transformation of a tile whose
// components it cannot join: G.2 and G.3 take three components of one
// separation, bit depth and filter. It reads the coding parameters alone.
func checkMCT(cs *codestream, d *tileDecoder) error {
	if len(d.comps) < 3 {
		return fmt.Errorf("%w: multiple component transformation over %d components", ErrMalformed, len(d.comps))
	}
	c0, c1, c2 := cs.components[0], cs.components[1], cs.components[2]
	rev := d.comps[0].style.reversible
	if c1 != c0 || c2 != c0 || d.comps[1].style.reversible != rev || d.comps[2].style.reversible != rev {
		return fmt.Errorf("%w: multiple component transformation over unlike components", ErrMalformed)
	}
	return nil
}

// place writes one tile-component into the component's samples.
func (c *Component) place(tc *tileComponent) {
	s := c.sampler()
	w := tc.x1 - tc.x0
	for y := tc.y0; y < tc.y1; y++ {
		at := (y-c.y0)*c.Width + tc.x0 - c.x0
		s.row(c.Samples[at:at+w], &tc.coeffs, (y-tc.y0)*tc.coeffs.stride)
	}
}

// sampler turns reconstructed coefficients into samples of one component.
type sampler struct {
	lo, hi, shift int64
}

// sampler returns the sampler of the component's depth and signedness.
func (c *Component) sampler() sampler {
	shift := int64(1) << (c.Precision - 1)
	if c.Signed {
		return sampler{lo: -shift, hi: shift - 1}
	}
	return sampler{lo: 0, hi: int64(1)<<c.Precision - 1, shift: shift}
}

// row sets dst[i] to coefficient j+i of p as a sample: rounded, level shifted
// back if unsigned (T.800, G.1.2) and clipped to the component's range, the
// typical answer G.1.2 NOTE gives to values quantization pushed outside it. A
// coefficient of damaged data that is not a number is the lowest sample. It
// takes a row at a time to choose between the planes once.
func (s sampler) row(dst []int32, p *plane, j int) {
	if p.ints != nil {
		for i, v := range p.ints[j : j+len(dst)] {
			dst[i] = s.clip(int64(v))
		}
		return
	}
	shift := int(s.shift)                          // fits int: within maxSampleBits
	lo, hi := int(s.lo-s.shift), int(s.hi-s.shift) // fits int: within maxSampleBits
	for i, v := range p.floats[j : j+len(dst)] {
		dst[i] = int32(numeric.ClampInt(math.Round(float64(v)), lo, hi) + shift) //nolint:gosec // the value lies in [lo, hi], within maxSampleBits.
	}
}

// clip returns the rounded coefficient v as a sample.
func (s sampler) clip(v int64) int32 {
	return int32(min(max(v+s.shift, s.lo), s.hi)) //nolint:gosec // the value lies in [lo, hi], within maxSampleBits.
}
