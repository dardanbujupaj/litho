package jbig2

import (
	"context"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/filter/ccitt"
	"github.com/gotenberg/litho/pkg/internal/filter/mq"
)

// regionInfoSize is the length of the region segment information field that
// begins every region segment's data part (ITU-T T.88, 7.4.1).
const regionInfoSize = 17

// regionInfo is the region segment information field of T.88, 7.4.1.
type regionInfo struct {
	width, height int64
	x, y          int64
	combineOp     int
}

// parseRegionInfo reads the region segment information field at the start of
// a region segment's data part.
func parseRegionInfo(data []byte) (regionInfo, error) {
	c := &cursor{b: data}
	info := regionInfo{
		width:  int64(c.u32()),
		height: int64(c.u32()),
		x:      int64(c.u32()),
		y:      int64(c.u32()),
	}
	flags := c.u8()
	if c.err != nil {
		return regionInfo{}, c.err
	}
	// 7.4.1.5: bits 0-2 carry the external combination operator, and values
	// above REPLACE are undefined.
	info.combineOp = int(flags & 7)
	if info.combineOp > combineReplace {
		return regionInfo{}, fmt.Errorf("%w: region combination operator %d", ErrMalformed, info.combineOp)
	}
	return info, nil
}

// genericATBytes is the length of the generic region segment AT flags field
// for a template: four AT pixels of two bytes for template 0, one otherwise
// (T.88, 7.4.6.3).
func genericATBytes(template int) int {
	if template == 0 {
		return 8
	}
	return 2
}

// genericParams holds the parameters of the generic region decoding procedure
// that the arithmetic path uses (T.88, Table 2). USESKIP is expressed by a
// non-nil skip bitmap; only the gray-scale planes of a halftone region set it
// (Table C.4), since generic region, symbol and pattern bitmaps fix it to 0.
type genericParams struct {
	width, height int
	template      int
	tpgdon        bool
	skip          *Bitmap
	// at holds the (x, y) offsets of the adaptive template pixels A1 to A4;
	// only A1 is used unless template is 0.
	at [4][2]int
}

// templateRun is one row of fixed template pixels: those at horizontal offsets
// x0 to x1 inclusive, dy rows above the pixel being decoded.
type templateRun struct{ dy, x0, x1 int }

// genericTemplates lists the fixed pixels of each generic region template,
// ITU-T T.88 Figures 3 to 6, top row first. The adaptive pixels are not part
// of these runs; their nominal positions are in Table 5.
var genericTemplates = [4][]templateRun{
	{{-2, -1, 1}, {-1, -2, 2}, {0, -4, -1}}, // Figure 3: 12 fixed pixels, A1-A4
	{{-2, -1, 2}, {-1, -2, 2}, {0, -3, -1}}, // Figure 4: 12 fixed pixels, A1
	{{-2, -1, 1}, {-1, -2, 1}, {0, -2, -1}}, // Figure 5: 9 fixed pixels, A1
	{{-1, -3, 1}, {0, -4, -1}},              // Figure 6: 9 fixed pixels, A1
}

// nominalTemplates is each template with its adaptive pixels at their nominal
// positions (T.88, Table 5), the ones at which decodeGeneric reads none of them
// on its own: each continues a row of fixed pixels, so at holds the positions,
// runs the lengthened rows, and sltp the values of Figures 8 to 11 gathered in
// the order of runs.
var nominalTemplates = [4]struct {
	at   [4][2]int
	runs []templateRun
	sltp uint32
}{
	{[4][2]int{{3, -1}, {-3, -1}, {2, -2}, {-2, -2}}, []templateRun{{-2, -2, 2}, {-1, -3, 3}, {0, -4, -1}}, 0x9B25},
	{[4][2]int{{3, -1}}, []templateRun{{-2, -1, 2}, {-1, -2, 3}, {0, -3, -1}}, 0x0795},
	{[4][2]int{{2, -1}}, []templateRun{{-2, -1, 1}, {-1, -2, 2}, {0, -2, -1}}, 0x00E5},
	{[4][2]int{{2, -1}}, []templateRun{{-1, -3, 2}, {0, -4, -1}}, 0x0195},
}

// sltpPixels gives, per template, the pixel values of the context T.88 uses to
// decode SLTP (Figures 8 to 11): the fixed pixels row by row, left to right,
// followed by A1 to A4. The AT pixels take these values wherever they have
// been moved (6.2.5.7 step 3 b, NOTE).
var sltpPixels = [4]struct{ fixed, at []uint32 }{
	{fixed: []uint32{0, 0, 1, 1, 1, 0, 0, 1, 0, 1, 0, 1}, at: []uint32{0, 0, 1, 1}}, // Figure 8
	{fixed: []uint32{0, 0, 1, 1, 1, 1, 0, 0, 1, 1, 0, 1}, at: []uint32{0}},          // Figure 9
	{fixed: []uint32{0, 0, 1, 1, 1, 0, 0, 0, 1}, at: []uint32{1}},                   // Figure 10
	{fixed: []uint32{0, 1, 1, 0, 0, 0, 1, 0, 1}, at: []uint32{1}},                   // Figure 11
}

// atCount is the number of adaptive template pixels a template uses.
func atCount(template int) int {
	if template == 0 {
		return 4
	}
	return 1
}

// sltpContext returns the context value used to decode SLTP for a template
// whose adaptive pixels have been moved, in the bit order decodeGeneric then
// gathers pixels in: fixed pixels first, row by row from the top, left to
// right, then A1 to A4. T.88, 6.2.5.7 step 3 ii leaves the gathering order to
// the decoder provided it is consistent; the sltp values of nominalTemplates
// follow the other order it uses.
func sltpContext(template int) uint32 {
	var cx uint32
	for _, v := range sltpPixels[template].fixed {
		cx = cx<<1 | v
	}
	for _, v := range sltpPixels[template].at {
		cx = cx<<1 | v
	}
	return cx
}

// genericContexts returns the number of contexts a template addresses: one
// per value of its 10 to 16 template pixels.
func genericContexts(template int) int {
	n := atCount(template)
	for _, run := range genericTemplates[template] {
		n += run.x1 - run.x0 + 1
	}
	return 1 << n
}

// decodeGeneric runs the generic region decoding procedure with template-based
// arithmetic coding, ITU-T T.88, 6.2.5.7, reading decisions from dec and
// adapting cx, which must hold genericContexts(p.template) contexts.
//
// The context of a pixel is the one before it shifted left, each row of the
// template taking in one new pixel, read from a window over that row's bytes.
// Only adaptive pixels moved off their nominal positions, which may then sit
// anywhere in the field of Figure 7, are read individually.
func decodeGeneric(ctx context.Context, p genericParams, dec *mq.Decoder, cx []mq.Context) (*Bitmap, error) {
	if p.template < 0 || p.template > 3 {
		return nil, fmt.Errorf("%w: generic region template %d", ErrMalformed, p.template)
	}
	if len(cx) != genericContexts(p.template) {
		return nil, fmt.Errorf("generic region template %d needs %d contexts, got %d", p.template, genericContexts(p.template), len(cx))
	}
	bm, err := newBitmap(p.width, p.height)
	if err != nil {
		return nil, err
	}
	// A region of no columns has no pixel, and the budget charges it no unit
	// however tall it is, so its rows are not walked. That leaves the TPGDON
	// decisions of dec unread: the one caller that sets tpgdon drops dec with
	// the region.
	if p.width == 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return bm, nil
	}
	nominal := &nominalTemplates[p.template]
	runs, adaptive := nominal.runs, p.at[:0]
	var sltp uint32
	if n := atCount(p.template); slices.Equal(p.at[:n], nominal.at[:n]) {
		sltp = nominal.sltp
	} else {
		runs, adaptive = genericTemplates[p.template], p.at[:n]
		sltp = sltpContext(p.template)
	}

	// Per row, indexed by its distance above the pixel: the context bit its
	// newest pixel enters at, and that pixel's offset from the one decoded.
	var pos [3]uint
	var reach [3]int
	var bits uint
	for i := len(runs) - 1; i >= 0; i-- {
		run := runs[i]
		pos[-run.dy], reach[-run.dy] = bits, run.x1
		bits += uint(run.x1 - run.x0 + 1) // fits uint: x0 <= x1
	}
	// keep drops the pixel leaving each row as the context shifts.
	keep := (uint32(1)<<bits - 1) &^ (1<<pos[0] | 1<<pos[1] | 1<<pos[2])
	pos1, pos2 := pos[1]&31, pos[2]&31
	// A window shifted left by align has the next pixel of its row in bit 31.
	align1, align2 := uint(17+reach[1])&31, uint(17+reach[2])&31 // fits uint: a reach is 1 to 3

	ltp := 0
	for y := range p.height {
		if y%rowsPerCancelCheck == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		line := bm.Data[y*bm.Stride : (y+1)*bm.Stride]
		if p.tpgdon {
			ltp ^= dec.Decode(&cx[sltp])
			if ltp == 1 {
				// 6.2.5.7 step 3 c: a typical row repeats the row above; the
				// first row has none, and a pixel outside the bitmap is 0.
				if y > 0 {
					copy(line, bm.Data[(y-1)*bm.Stride:])
				}
				continue
			}
		}

		// The rows the template reaches; one above the bitmap stays nil, which
		// byteOrZero reads as 0.
		var row1, row2 []byte
		if y >= 1 {
			row1 = bm.Data[(y-1)*bm.Stride : y*bm.Stride]
		}
		if y >= 2 && len(runs) == 3 {
			row2 = bm.Data[(y-2)*bm.Stride : (y-1)*bm.Stride]
		}
		window1, window2 := byteOrZero(row1, 0), byteOrZero(row2, 0)
		context := window1>>(7-reach[1])<<pos1 | window2>>(7-reach[2])<<pos2
		for i := range line {
			x := 8 * i
			// The check due inside this byte's pixels is made before them.
			if x%pixelsPerCancelCheck == pixelsPerCancelCheck-8 && p.width-x >= 8 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			window1 = window1<<8 | byteOrZero(row1, i+1)
			window2 = window2<<8 | byteOrZero(row2, i+1)
			next1, next2 := window1<<align1, window2<<align2
			for j := range min(8, p.width-x) {
				var bit uint32
				// 6.2.5.7 step 3 d i: a skipped pixel is 0 and is not decoded.
				if p.skip == nil || p.skip.pixel(x+j, y) == 0 {
					full := context
					for _, at := range adaptive {
						full = full<<1 | bm.pixel(x+j+at[0], y+at[1])
					}
					// Stored at once: an adaptive pixel may be the one just
					// decoded.
					if dec.Decode(&cx[full]) != 0 {
						bit = 1
						line[i] |= 0x80 >> j
					}
				}
				context = context<<1&keep | bit | next1>>31<<pos1 | next2>>31<<pos2
				next1 <<= 1
				next2 <<= 1
			}
		}
	}
	return bm, nil
}

// byteOrZero returns row[i], or 0 past the end of row: a pixel outside a bitmap
// is 0 (T.88, 6.2.5.2), as are the padding bits of its last byte.
func byteOrZero(row []byte, i int) uint32 {
	if i < len(row) {
		return uint32(row[i])
	}
	return 0
}

// rowsPerCancelCheck is how many bitmap rows a decoding loop decodes between
// checks of its context for cancellation. It bounds the pixels between two
// checks only for narrow rows: the byte cap and the work budget bound an area,
// so a bitmap of one row may be hundreds of millions of pixels wide.
const rowsPerCancelCheck = 16

// pixelsPerCancelCheck is how many pixels of one row a decoding loop decodes
// between checks of its context. With rowsPerCancelCheck it keeps the pixels
// between two checks to about a million, whatever the shape of the bitmap.
const pixelsPerCancelCheck = 1 << 16

// decodeMMR runs the generic region decoding procedure with MMR coding, ITU-T
// T.88, 6.2.6: T.6 two-dimensional coding in which black decodes to 1. The
// data length is known wherever this is called, so a missing EOFB is not an
// error (6.2.6).
func decodeMMR(ctx context.Context, width, height int, data []byte) (*Bitmap, error) {
	bm, _, err := decodeMMRBlock(ctx, width, height, data)
	return bm, err
}

// decodeMMRBlock decodes an MMR-coded bitmap and the EOFB that may end it,
// and reports how many whole bytes they occupied, so a following block can
// start after it (T.88 6.2.6: MMR data consumes an integral number of bytes).
func decodeMMRBlock(ctx context.Context, width, height int, data []byte) (*Bitmap, int, error) {
	bm, err := newBitmap(width, height)
	if err != nil {
		return nil, 0, err
	}
	if width == 0 || height == 0 {
		return bm, 0, nil
	}
	// The rows are the bitmap, whose area its caller has already bounded, so
	// they need no output cap of their own beyond its size.
	rows, used, err := ccitt.DecodeBlock(ctx, data, ccitt.Params{K: -1, Columns: width, Rows: height, BlackIs1: true, MaxOutput: int64(bm.Stride) * int64(height)})
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, err
		}
		return nil, 0, fmt.Errorf("%w: MMR data of %d rows of %d pixels: %w", ErrMalformed, height, width, err)
	}
	copy(bm.Data, rows)
	return bm, used, nil
}
