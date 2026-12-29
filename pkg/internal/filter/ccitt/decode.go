package ccitt

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// maxColumns bounds the width of a row. It is an anti-DoS guard, not
// spec-mandated: Columns comes from the file, and every row costs Columns/8
// bytes of output and a reference line of up to Columns changes. A 1200 dpi
// scan of an A0 sheet is under 40,000 pixels wide.
const maxColumns = 1 << 17

// defaultMaxOutput bounds the bytes one Decode call returns when [Params]
// leaves MaxOutput zero. It is an anti-DoS guard, not spec-mandated: a few
// bytes of two-dimensional coding describe a whole white row, so a small
// stream can ask for an enormous image. It is the default stream budget,
// [limits.DefaultMaxStreamBytes], which package filter hands on as MaxOutput
// from the document's own budget.
const defaultMaxOutput = limits.DefaultMaxStreamBytes

// ctxRows is how many rows are decoded between checks of the context.
const ctxRows = 256

// The room made for the output once the first row decodes, from the rows
// [Params] asks for: at most preallocPerByte bytes for each byte of data,
// since the file may state far more rows than it holds, and maxPrealloc in
// all. Neither refuses anything: rows past the room grow the output.
const (
	preallocPerByte = 32
	maxPrealloc     = 8 << 20
)

// Params are the CCITTFaxDecode parameters of ISO 32000-1, Table 11.
type Params struct {
	// K selects the coding: negative for pure two-dimensional (ITU-T T.6,
	// Group 4), zero for pure one-dimensional (T.4, Group 3), positive for
	// mixed coding, where a tag bit before each row names its coding.
	K int
	// EndOfLine reports that every row is preceded by an end-of-line code.
	// The decoder accepts one wherever a row may start either way.
	EndOfLine bool
	// EncodedByteAlign reports that every row begins on a byte boundary.
	EncodedByteAlign bool
	// Columns is the width in pixels, and Rows the height, or 0 when the
	// data alone says where it ends.
	Columns, Rows int
	// EndOfBlock reports that the data ends with an end-of-block pattern.
	// The decoder stops at one whether it is announced or not.
	EndOfBlock bool
	// BlackIs1 makes 1 bits black; by default 0 bits are.
	BlackIs1 bool
	// MaxOutput bounds the bytes the call returns, or 0 for
	// defaultMaxOutput. It is not a Table 11 parameter: the caller sets it
	// from its resource budget.
	MaxOutput int64
}

// DefaultParams returns the parameters an empty parameter dictionary
// describes (ISO 32000-1, Table 11).
func DefaultParams() Params {
	return Params{Columns: 1728, EndOfBlock: true}
}

// Decode decodes CCITT facsimile data into rows of 1-bit pixels, each row
// padded to a whole byte, most significant bit first.
//
// Rows are decoded until Rows rows are done, an end-of-block pattern appears,
// or the data runs out. A row the data breaks off in, or garbles, ends the
// decoding: the rows before it are returned, and an error only when there are
// none.
//
// A row in a coding the decoder lacks, uncompressed mode (ITU-T T.4, 4.2 and
// T.6, 2.2.2), ends the decoding too, but the data goes on past it, so the
// rows before it are returned with an error wrapping [ErrPartial]: a caller
// can then tell them from a whole image. In the first row, with no row before
// it, the decoder refuses the data with [ErrUnsupported].
//
// An error wraps [ErrLimit] for Columns below 1 or above 131,072, or for rows
// past MaxOutput bytes, whether Rows asks for them or the data holds them. It
// wraps [ErrMalformed] for a negative Rows, or for a first row the data breaks
// off in or garbles. A cancelled ctx returns its error.
//
// Decode is safe for concurrent use: it keeps no state between calls.
func Decode(ctx context.Context, data []byte, p Params) ([]byte, error) {
	out, _, err := decode(ctx, data, p, false, 0)
	return out, err
}

// Check reports whether [Decode] refuses data with [ErrUnsupported], and
// decodes its first row alone to find out. Decode returns the rows before one
// it cannot decode and fails only when there are none, so a coding it lacks
// refuses the data in the first row or not at all: past it, the coding ends
// the rows Decode returns with [ErrPartial]. Check returns the error
// Decode fails with there: that refusal, or the error of a malformed first row
// or of parameters Decode refuses before it, and nil when the first row
// decodes or the data holds none.
//
// Check is safe for concurrent use: it keeps no state between calls.
func Check(ctx context.Context, data []byte, p Params) error {
	_, _, err := decode(ctx, data, p, false, 1)
	return err
}

// DecodeBlock decodes exactly Rows rows as [Decode] does, then, for
// two-dimensional coding (K negative), the end-of-block pattern if one
// follows them, and reports how many whole bytes the rows and the pattern
// occupy. It serves a block embedded in a format whose data goes on after
// it, as JBIG2 embeds T.6 bitplanes (ITU-T T.88, 6.2.6). Data that holds
// fewer rows, or garbles one, is an error wrapping [ErrMalformed], and so is
// Rows below 1. A row in a coding the decoder lacks is one wrapping
// [ErrUnsupported]. The limits and ctx act as in [Decode].
//
// DecodeBlock is safe for concurrent use: it keeps no state between calls.
func DecodeBlock(ctx context.Context, data []byte, p Params) ([]byte, int, error) {
	if p.Rows < 1 {
		return nil, 0, fmt.Errorf("%w: a block of %d rows", ErrMalformed, p.Rows)
	}
	out, used, err := decode(ctx, data, p, true, 0)
	if err != nil {
		return nil, 0, err
	}
	if len(out)/((p.Columns+7)/8) < p.Rows {
		return nil, 0, fmt.Errorf("%w: data ends after %d of %d rows", ErrMalformed, len(out)/((p.Columns+7)/8), p.Rows)
	}
	return out, used, nil
}

// decode decodes rows as [Decode] and [DecodeBlock] describe, and reports
// the whole bytes consumed. When block is set a garbled row is an error
// whatever precedes it, and the end-of-block pattern after the last row is
// consumed. maxRows, when above 0, stops the decoding after that many rows,
// for [Check].
func decode(ctx context.Context, data []byte, p Params, block bool, maxRows int) ([]byte, int, error) {
	if p.Columns < 1 || p.Columns > maxColumns {
		return nil, 0, fmt.Errorf("%w: %d columns", ErrLimit, p.Columns)
	}
	if p.Rows < 0 {
		return nil, 0, fmt.Errorf("%w: %d rows", ErrMalformed, p.Rows)
	}
	maxOutput := p.MaxOutput
	if maxOutput <= 0 {
		maxOutput = defaultMaxOutput
	}
	rowBytes := (p.Columns + 7) / 8
	if int64(p.Rows) > maxOutput/int64(rowBytes) {
		return nil, 0, fmt.Errorf("%w: %d rows of %d columns", ErrLimit, p.Rows, p.Columns)
	}
	d := &decoder{r: bitReader{data: data}, p: p}
	var out []byte
	for row := 0; (p.Rows == 0 || row < p.Rows) && (maxRows == 0 || row < maxRows); row++ {
		if row%ctxRows == 0 {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
		}
		if int64(len(out)) > maxOutput-int64(rowBytes) {
			return nil, 0, fmt.Errorf("%w: more than %d bytes of rows", ErrLimit, maxOutput)
		}
		ok, err := d.row()
		if err != nil {
			if row > 0 && !block {
				// Not wrapped: the rows are returned, so the error must not
				// read as a refusal of the data.
				if errors.Is(err, ErrUnsupported) {
					return out, min((d.r.pos+7)/8, len(data)), fmt.Errorf("%w: row %d: %s", ErrPartial, row+1, err.Error())
				}
				break
			}
			return nil, 0, err
		}
		if !ok {
			break
		}
		if out == nil && p.Rows > 0 {
			rows := p.Rows
			if maxRows > 0 {
				rows = min(rows, maxRows)
			}
			// rows*rowBytes is within maxOutput, checked above, and the
			// whole within maxPrealloc, so it fits int.
			out = make([]byte, 0, min(int64(rows)*int64(rowBytes), int64(len(data))*preallocPerByte, maxPrealloc))
		}
		out = d.render(out)
	}
	if block && p.K < 0 {
		// EOFB is two end-of-line codes (T.6, 2.4.3).
		for range 2 {
			if !d.r.endOfLine() {
				break
			}
		}
	}
	return out, min((d.r.pos+7)/8, len(data)), nil //nolint:nilerr // A garbled row after the first ends the decoding and keeps the rows before it.
}

// decoder holds the state that runs from one row to the next.
type decoder struct {
	r bitReader
	p Params
	// ref and cur are the changing elements of the reference row and the row
	// being coded: the columns where the colour changes, from white at the
	// left edge, in increasing order.
	ref, cur []int
}

// row decodes the next row into d.cur, and reports false at the end of the
// data.
func (d *decoder) row() (bool, error) {
	if d.p.EncodedByteAlign {
		d.r.align()
	}
	eol := d.r.endOfLine()
	twoD := d.p.K < 0
	if d.p.K > 0 {
		tag, ok := d.r.bit()
		if !ok {
			return false, nil
		}
		twoD = tag == 0
	}
	// A second end-of-line where a row should begin is the end-of-block
	// pattern: RTC (T.4, 4.1.4) or EOFB (T.6, 2.4.3).
	if eol || d.p.K < 0 {
		if d.r.endOfLine() {
			return false, nil
		}
	}
	if !d.r.more() {
		return false, nil
	}
	d.ref, d.cur = d.cur, d.ref[:0]
	var err error
	if twoD {
		err = d.row2D()
	} else {
		err = d.row1D()
	}
	if err != nil {
		return false, err
	}
	// A change at the right edge is no pixel's. The changes increase, so
	// there is one of those at most.
	if n := len(d.cur); n > 0 && d.cur[n-1] >= d.p.Columns {
		d.cur = d.cur[:n-1]
	}
	return true, nil
}

// row1D decodes a row coded one-dimensionally (T.4, 4.1): runs of alternating
// colour from white, each a sum of make-up codes and a terminating code.
func (d *decoder) row1D() error {
	pos, black := 0, false
	for pos < d.p.Columns {
		run, err := d.r.run(black)
		if err != nil {
			return err
		}
		pos = min(pos+run, d.p.Columns)
		black = !black
		d.change(pos)
	}
	return nil
}

// row2D decodes a row coded two-dimensionally against d.ref (T.4, 4.2 and
// T.6, 2.2).
func (d *decoder) row2D() error {
	// The two sentinels go into d.ref itself, so that it keeps the room it
	// grew for them: row empties it before it is filled again.
	d.ref = append(d.ref, d.p.Columns, d.p.Columns)
	ref := d.ref
	a0, black := -1, false
	// Every element of ref before i is at or left of a0, which never moves
	// left inside a row, so each code's search goes on from the last one's:
	// starting over costs the square of the changes of a row.
	i := 0
	for a0 < d.p.Columns {
		mode, err := d.r.decode(modeTree)
		if err != nil {
			return err
		}
		for i < len(ref)-2 && ref[i] <= a0 {
			i++
		}
		b1, b2 := changes(ref, i, black)
		switch mode {
		case modePass:
			a0 = b2
		case modeHorizontal:
			first, err := d.r.run(black)
			if err != nil {
				return err
			}
			second, err := d.r.run(!black)
			if err != nil {
				return err
			}
			a1 := min(max(a0, 0)+first, d.p.Columns)
			a2 := min(a1+second, d.p.Columns)
			d.change(a1)
			d.change(a2)
			a0 = a2
		case modeExtension:
			return fmt.Errorf("%w: uncompressed mode", ErrUnsupported)
		default:
			a1 := b1 + verticalOffset[mode]
			if a1 < a0 || a1 < 0 || a1 > d.p.Columns {
				return fmt.Errorf("%w: vertical mode reaches column %d from %d", ErrMalformed, a1, a0)
			}
			d.change(a1)
			a0, black = a1, !black
		}
	}
	return nil
}

// verticalOffset is a1 - b1 for each vertical mode.
var verticalOffset = [...]int{
	modeV0: 0, modeVR1: 1, modeVR2: 2, modeVR3: 3,
	modeVL1: -1, modeVL2: -2, modeVL3: -3,
}

// changes returns b1, the first changing element of ref right of a0 whose
// colour is the opposite of a0's, and b2, the next one (T.4, 4.2.1.3.1). ref
// holds the changes to black at even indices and to white at odd ones, and
// ends with two sentinels at the row's width. i is the index of the first
// element right of a0, or of the first sentinel.
func changes(ref []int, i int, black bool) (int, int) {
	// A change to black is the opposite of white, at an even index.
	if (i%2 == 1) != black {
		i++
	}
	i = min(i, len(ref)-2)
	return ref[i], ref[i+1]
}

// change adds the changing element at column c to d.cur. Two at one column
// are a run of no pixels, which changes nothing and which the next row's
// changing elements must not see, so they cancel as they come: however many
// runs of no pixels the data codes, d.cur holds Columns+1 elements at most.
func (d *decoder) change(c int) {
	if n := len(d.cur); n > 0 && d.cur[n-1] == c {
		d.cur = d.cur[:n-1]
		return
	}
	d.cur = append(d.cur, c)
}

// render appends the pixels of d.cur to out as one packed row. The bits past
// the last column are 0.
func (d *decoder) render(out []byte) []byte {
	rowBytes := (d.p.Columns + 7) / 8
	start := len(out)
	white := byte(0xFF)
	if d.p.BlackIs1 {
		white = 0
	}
	out = slices.Grow(out, rowBytes)[:start+rowBytes]
	row := out[start:]
	row[0] = white
	for n := 1; n < len(row); n *= 2 {
		copy(row[n:], row[:n])
	}
	for i := 0; i < len(d.cur); i += 2 {
		to := d.p.Columns
		if i+1 < len(d.cur) {
			to = d.cur[i+1]
		}
		flip(row, d.cur[i], to)
	}
	if pad := d.p.Columns % 8; pad != 0 {
		row[rowBytes-1] &= 0xFF << (8 - pad)
	}
	return out
}

// flip inverts the pixels from column from up to column to, which is above
// from, the whole bytes between the ends at once.
func flip(row []byte, from, to int) {
	first, last := from>>3, (to-1)>>3
	head, tail := byte(0xFF)>>(from&7), byte(0xFF)<<(7-(to-1)&7)
	if first == last {
		row[first] ^= head & tail
		return
	}
	row[first] ^= head
	for i := first + 1; i < last; i++ {
		row[i] = ^row[i]
	}
	row[last] ^= tail
}
