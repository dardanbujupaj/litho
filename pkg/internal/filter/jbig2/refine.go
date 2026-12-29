package jbig2

import (
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/filter/mq"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// refineParams holds the parameters of the generic refinement region decoding
// procedure, ITU-T T.88 Table 6.
type refineParams struct {
	width, height int
	template      int
	reference     *Bitmap
	// dx and dy are GRREFERENCEDX and GRREFERENCEDY: the reference pixel
	// aligned with (x, y) of the refined bitmap is (x-dx, y-dy).
	dx, dy int64
	tpgron bool
	// at holds RA1, a pixel of the refined bitmap, and RA2, a pixel of the
	// reference; both are used only by template 0.
	at [2][2]int
}

// refineContexts returns the number of contexts a refinement template
// addresses: 8192 for the 13 pixels of template 0, 1024 for the 10 of
// template 1.
func refineContexts(template int) int {
	if template == 0 {
		return 1 << 13
	}
	return 1 << 10
}

// refPixel returns the pixel of b at (x, y), or 0 outside it (6.3.5.2). It
// takes 64-bit coordinates, since the reference offsets a stream gives can
// reach past the range of a 32-bit int, and narrows them only once inside b.
func refPixel(b *Bitmap, x, y int64) uint32 {
	if x < 0 || y < 0 || x >= int64(b.Width) || y >= int64(b.Height) {
		return 0
	}
	return b.pixel(intconv.Clamp(x), intconv.Clamp(y))
}

// refineSLTPContext is the context of Figures 14 and 15: every template pixel
// 0 except the reference pixel aligned with the pixel being decoded, in the bit
// order of decodeRefinement.
func refineSLTPContext(template int) uint32 {
	if template == 0 {
		return 1 << 5
	}
	return 1 << 3
}

// decodeRefinement runs the generic refinement region decoding procedure of
// ITU-T T.88, 6.3.5.6, reading decisions from dec and adapting cx, which must
// hold refineContexts(p.template) contexts, and charges its bitmap to b.
func decodeRefinement(ctx context.Context, p refineParams, dec *mq.Decoder, cx []mq.Context, b *budget) (*Bitmap, error) {
	if p.template != 0 && p.template != 1 {
		return nil, fmt.Errorf("%w: refinement template %d", ErrMalformed, p.template)
	}
	if len(cx) != refineContexts(p.template) {
		return nil, fmt.Errorf("refinement template %d needs %d contexts, got %d", p.template, refineContexts(p.template), len(cx))
	}
	if err := b.charge(int64(p.width), int64(p.height)); err != nil {
		return nil, err
	}
	bm, err := newBitmap(p.width, p.height)
	if err != nil {
		return nil, err
	}
	// A refinement of no columns has no pixel, and the budget charges it no
	// unit however tall it is, so its rows are not walked. That leaves the
	// TPGRON decisions of dec unread: the one caller that sets tpgron drops dec
	// with the region.
	if p.width == 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return bm, nil
	}
	sltp := refineSLTPContext(p.template)
	// RA1 and RA2 both at (-1, -1), their nominal positions, continue the rows
	// above and are read with them.
	nominal := p.at == [2][2]int{{-1, -1}, {-1, -1}}
	// The reference pixel of pixel 8i+j of a row is pixel 8(i+q)+sh+j of its
	// own. A reference offset past the clamp reads 0 everywhere, as at it.
	origin := -min(max(p.dx, -int64(p.reference.Width)-2), int64(p.width)+2)
	q, sh := int(origin>>3), uint(origin&7) // fits int: an eighth of a width; fits uint: below 8
	// tail clears the padding bits of a reference row, which are set in a
	// region filled with 1 pixels.
	tail := uint32(0xFF) << uint(-p.reference.Width&7) & 0xFF // fits uint: below 8
	ltp := 0
	for y := range p.height {
		if y%rowsPerCancelCheck == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if p.tpgron {
			ltp ^= dec.Decode(&cx[sltp])
		}
		line := bm.Data[y*bm.Stride : (y+1)*bm.Stride]
		// The rows the templates reach: one of the bitmap being decoded, three of
		// the reference. One outside its bitmap stays nil and reads as 0.
		var above []byte
		if y >= 1 {
			above = bm.Data[(y-1)*bm.Stride : y*bm.Stride]
		}
		ry := int64(y) - p.dy
		row0, row1, row2 := referenceRow(p.reference, ry-1), referenceRow(p.reference, ry), referenceRow(p.reference, ry+1)
		// Each window holds the bytes around those being decoded, the newest
		// lowest.
		wa := byteOrZero(above, 0)
		w0 := refByte(row0, q-1, tail)<<16 | refByte(row0, q, tail)<<8 | refByte(row0, q+1, tail)
		w1 := refByte(row1, q-1, tail)<<16 | refByte(row1, q, tail)<<8 | refByte(row1, q+1, tail)
		w2 := refByte(row2, q-1, tail)<<16 | refByte(row2, q, tail)<<8 | refByte(row2, q+1, tail)
		var prev uint32 // the pixel left of the one decoded
		for i := range line {
			x := 8 * i
			// The check due inside this byte's pixels is made before them.
			if x%pixelsPerCancelCheck == pixelsPerCancelCheck-8 && p.width-x >= 8 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			wa = wa<<8 | byteOrZero(above, i+1)
			w0 = w0<<8 | refByte(row0, i+q+2, tail)
			w1 = w1<<8 | refByte(row1, i+q+2, tail)
			w2 = w2<<8 | refByte(row2, i+q+2, tail)
			// Aligned so that the pixels left of, at and right of pixel x+j are
			// bits 24-j to 22-j.
			na, n0, n1, n2 := wa<<8, w0<<sh, w1<<sh, w2<<sh
			for j := range min(8, p.width-x) {
				s := uint(22-j) & 31 // fits uint: 15 to 22
				a, g0, g1, g2 := na>>s&7, n0>>s&7, n1>>s&7, n2>>s&7
				var bit uint32
				// 6.3.5.6 step 3 d: a pixel whose 3x3 reference neighbourhood
				// (Figure 16) is uniform takes that value undecoded.
				if ltp == 1 && (g0|g1|g2 == 0 || g0&g1&g2 == 7) {
					bit = g1 & 1
				} else {
					// T.88, 6.3.5.6 step 3 c ii leaves the bit order to the decoder
					// provided it is consistent. From the most significant bit:
					var c uint32
					if p.template == 0 {
						// Figure 12: (0, -1), (1, -1), (-1, 0) and RA1 of the bitmap;
						// (0, -1), (1, -1), (-1, 0), (0, 0), (1, 0), (-1, 1), (0, 1),
						// (1, 1) and RA2 of the reference.
						ra1, ra2 := a>>2, g0>>2
						if !nominal {
							ra1 = bm.pixel(x+j+p.at[0][0], y+p.at[0][1])
							ra2 = refPixel(p.reference, int64(x+j)-p.dx+int64(p.at[1][0]), ry+int64(p.at[1][1]))
						}
						c = a&3<<11 | prev<<10 | ra1<<9 | g0&3<<7 | g1<<4 | g2<<1 | ra2
					} else {
						// Figure 13: (-1, -1), (0, -1), (1, -1) and (-1, 0) of the
						// bitmap; (0, -1), (-1, 0), (0, 0), (1, 0), (0, 1) and (1, 1)
						// of the reference.
						c = a<<7 | prev<<6 | g0&2<<4 | g1<<2 | g2&3
					}
					if dec.Decode(&cx[c]) != 0 {
						bit = 1
					}
				}
				// Stored at once: RA1 may be the pixel just decoded.
				if bit != 0 {
					line[i] |= 0x80 >> j
				}
				prev = bit
			}
		}
	}
	return bm, nil
}

// referenceRow returns row y of a reference, or nil outside it.
func referenceRow(b *Bitmap, y int64) []byte {
	if y < 0 || y >= int64(b.Height) {
		return nil
	}
	return b.Data[intconv.Clamp(y)*b.Stride:][:b.Stride] // fits int: within len(b.Data)
}

// refByte returns byte i of a reference row, its last one masked by tail, or 0
// outside the row: a pixel outside the reference is 0 (6.3.5.2). The reference
// may lie anywhere, so i may be negative.
func refByte(row []byte, i int, tail uint32) uint32 {
	if i < 0 {
		return 0
	}
	if i == len(row)-1 {
		return uint32(row[i]) & tail
	}
	return byteOrZero(row, i)
}
