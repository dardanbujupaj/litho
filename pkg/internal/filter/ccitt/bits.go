package ccitt

import (
	"fmt"
	"math"
)

// maxFillBits bounds the zero bits of an end-of-line code, fill included:
// endOfLine takes a run this long, 128 MiB of zeros, for no end-of-line. It is
// not spec-mandated: T.4, 4.1.2 allows fill of any length.
const maxFillBits = 1 << 30

// bitReader reads data most significant bit first.
type bitReader struct {
	data []byte
	pos  int
}

// bit returns the next bit, and false past the end of the data.
func (r *bitReader) bit() (int, bool) {
	// Testing pos+8 also ends the data where that sum overflows an int, so no
	// position is too large to round up to a whole byte. Where int has 32
	// bits, only the first 256 MiB less one byte of the data are read.
	if uint((r.pos+8)>>3) > uint(len(r.data)) {
		return 0, false
	}
	b := int(r.data[r.pos>>3]>>(7-r.pos&7)) & 1
	r.pos++
	return b, true
}

// align moves to the next byte boundary.
func (r *bitReader) align() {
	r.pos = (r.pos + 7) &^ 7
}

// zeros counts the zero bits from the current position, up to limit, and
// reports whether a one bit follows them within the data.
func (r *bitReader) zeros(limit int) (int, bool) {
	n := 0
	// The data ends where bit ends it.
	for p := r.pos; uint((p+8)>>3) <= uint(len(r.data)) && n < limit; p++ {
		if r.data[p>>3]>>(7-p&7)&1 == 1 {
			return n, true
		}
		n++
	}
	return n, false
}

// endOfLine consumes an end-of-line code, eleven or more zero bits then a one
// (T.4, 4.1.2: fill bits may precede it, within maxFillBits), and reports
// whether one was there.
func (r *bitReader) endOfLine() bool {
	n, one := r.zeros(maxFillBits)
	if !one || n < 11 {
		return false
	}
	r.pos += n + 1
	return true
}

// more reports whether a row can still begin here. Twelve zero bits with no
// end-of-line code are padding: every code T.4 and T.6 define holds a one bit
// within its first eight.
func (r *bitReader) more() bool {
	n, one := r.zeros(12)
	return one && n < 12
}

// peek returns the next codeBits bits without reading them, and how many bits
// from the current position on are data: at least codeBits unless the data ends
// sooner. The bits past the data are 0.
func (r *bitReader) peek() (uint32, int) {
	// The data ends where bit ends it: where int has 32 bits, no byte past
	// the last one with bit positions is read.
	data := r.data[:min(len(r.data), math.MaxInt>>3)]
	i, skip := r.pos>>3, r.pos&7
	var word uint32 // the three bytes from i on, which hold skip+codeBits bits
	have := 24 - skip
	if i < len(data)-2 {
		word = uint32(data[i])<<16 | uint32(data[i+1])<<8 | uint32(data[i+2])
	} else {
		for j := range 3 {
			word <<= 8
			if i+j < len(data) {
				word |= uint32(data[i+j])
			}
		}
		have = max(8*(len(data)-i)-skip, 0)
	}
	return word >> (24 - codeBits - skip) & (1<<codeBits - 1), have
}

// decode reads one code of t. An error leaves the position after the bit that
// failed, or at the end of the data.
func (r *bitReader) decode(t *tree) (int, error) {
	next, have := r.peek()
	entry := t[slot(next)]
	n := int(entry & 0xF)
	if entry == 0 {
		n = t.stray(next)
	}
	if n > have {
		r.pos += have
		return 0, fmt.Errorf("%w: data ends inside a code", ErrMalformed)
	}
	r.pos += n
	if entry == 0 {
		return 0, fmt.Errorf("%w: invalid code at bit %d", ErrMalformed, r.pos)
	}
	return int(entry >> 4), nil
}

// run reads one run length of the given colour: make-up codes, then the
// terminating code that ends every run (T.4, 4.1.1).
func (r *bitReader) run(black bool) (int, error) {
	t := whiteTree
	if black {
		t = blackTree
	}
	total := 0
	for {
		v, err := r.decode(t)
		if err != nil {
			return 0, err
		}
		total += v
		if v < 64 {
			return total, nil
		}
		if total > maxColumns {
			return 0, fmt.Errorf("%w: run of more than %d pixels", ErrMalformed, maxColumns)
		}
	}
}
