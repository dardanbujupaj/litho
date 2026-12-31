package dct

import "fmt"

// huffman is a decoding table built as ITU-T T.81, Annex C and F.2.2.3
// describe: for each code length l, the codes of that length run from
// minCode[l] to maxCode[l], and the value of code minCode[l]+k is
// values[valPtr[l]+k]. A length with no code has a maxCode of -1.
type huffman struct {
	minCode, maxCode [maxCodeLength + 1]int
	valPtr           [maxCodeLength + 1]int
	values           []byte
	// look is nil until the first decode builds it: a file may define
	// thousands of tables it never reads a symbol with.
	look *lookTable
}

// lookBits is the longest code one look in a [lookTable] resolves. Nine
// covers the frequent codes and keeps the table at 1 KiB.
const lookBits = 9

// lookTable gives, for each value of the next lookBits bits, the length of
// the code they start with in the high byte and its value in the low one, or
// 0 when they start no code of at most lookBits bits.
type lookTable [1 << lookBits]uint16

// buildLook fills the lookahead table from the codes of up to lookBits bits.
func (h *huffman) buildLook() {
	h.look = new(lookTable)
	for l := 1; l <= lookBits; l++ {
		for code := h.minCode[l]; code <= h.maxCode[l]; code++ {
			// Every value that starts with the code, whatever follows it.
			entry := uint16(l<<8) | uint16(h.values[h.valPtr[l]+code-h.minCode[l]])
			span := h.look[code<<(lookBits-l) : (code+1)<<(lookBits-l)]
			for i := range span {
				span[i] = entry
			}
		}
	}
}

// newHuffman builds a table from the BITS counts and HUFFVAL list of a DHT
// segment (T.81, B.2.4.2 and C.2). The table keeps values, which the caller
// must not modify while the table is in use.
func newHuffman(counts [16]byte, values []byte) (*huffman, error) {
	total := 0
	for _, c := range counts {
		total += int(c)
	}
	if total > 256 || total != len(values) {
		return nil, fmt.Errorf("%w: Huffman table of %d codes and %d values", ErrMalformed, total, len(values))
	}
	h := &huffman{values: values}
	code, k := 0, 0
	for l := 1; l <= maxCodeLength; l++ {
		n := int(counts[l-1])
		if n == 0 {
			h.maxCode[l] = -1
		} else {
			h.valPtr[l] = k
			h.minCode[l] = code
			code += n
			k += n
			h.maxCode[l] = code - 1
		}
		// Codes of the next length continue from these, one bit longer.
		if code > 1<<l {
			return nil, fmt.Errorf("%w: Huffman table overflows %d-bit codes", ErrMalformed, l)
		}
		code <<= 1
	}
	return h, nil
}

// nextTable reads the first table of the body b of a DHT segment (T.81,
// B.2.4.2), whose class, 0 for DC and 1 for AC, has slots tables. It returns
// the class, the slot, the table, which keeps the values in b, and the rest of
// b.
func nextTable(b []byte, slots int) (class, slot int, h *huffman, rest []byte, err error) {
	if len(b) < 17 {
		return 0, 0, nil, nil, fmt.Errorf("%w: Huffman table of %d bytes", ErrMalformed, len(b))
	}
	class, slot = int(b[0]>>4), int(b[0]&15)
	counts := [16]byte(b[1:17])
	total := 0
	for _, c := range counts {
		total += int(c)
	}
	if class > 1 || slot >= slots || len(b) < 17+total {
		return 0, 0, nil, nil, fmt.Errorf("%w: Huffman table %d/%d", ErrMalformed, class, slot)
	}
	h, err = newHuffman(counts, b[17:17+total])
	return class, slot, h, b[17+total:], err
}

// next returns the value of the code that acc starts with, a reader's n bits
// read ahead with zeros below them, and the code's length, or a length of 0
// when the code is longer than n or than lookBits, or there is none.
func (h *huffman) next(acc uint32, n int) (byte, int) {
	if h.look == nil {
		h.buildLook()
	}
	// A code that ends within the n bits is the data's, whatever follows them.
	e := h.look[acc>>(32-lookBits)]
	if size := int(e >> 8); size <= n {
		return byte(e), size //nolint:gosec // The low byte is the value.
	}
	return 0, 0
}

// decode reads one value (T.81, F.2.2.3, DECODE).
func (h *huffman) decode(r *bitReader) (byte, error) {
	if v, size := h.next(r.acc, r.n); size != 0 {
		r.acc <<= size
		r.n -= size
		return v, nil
	}
	return h.decodeLong(r)
}

// decodeLong reads a value decode did not find among the bits held: its code
// is longer than they are, or than lookBits, or there is none.
func (h *huffman) decodeLong(r *bitReader) (byte, error) {
	// The code takes every bit held, up to lookBits of them.
	k := min(r.n, lookBits)
	code := int(r.acc >> (32 - k)) // fits int: at most lookBits bits
	r.acc <<= k
	r.n -= k
	if k < lookBits {
		// Fill only now, with no bit held, so the reader counts the bits past
		// the end of its data as reading bit by bit counts them.
		r.fill()
		e := h.look[code<<(lookBits-k)|int(r.acc>>(32-lookBits+k))] // fits int: fewer than lookBits bits
		if size := int(e >> 8); size != 0 {
			r.acc <<= size - k
			r.n -= size - k
			return byte(e), nil //nolint:gosec // The low byte is the value.
		}
	}
	for l := k + 1; l <= maxCodeLength; l++ {
		code = code<<1 | r.bit()
		if h.maxCode[l] >= 0 && code <= h.maxCode[l] {
			return h.values[h.valPtr[l]+code-h.minCode[l]], nil
		}
	}
	return 0, fmt.Errorf("%w: invalid Huffman code", ErrMalformed)
}

// receiveExtend reads an s-bit magnitude and extends it to a signed value
// (T.81, F.2.2.1, RECEIVE and EXTEND).
func receiveExtend(r *bitReader, s int) int {
	if s == 0 {
		return 0
	}
	v := r.bits(s)
	if v < 1<<(s-1) {
		v += -1<<s + 1
	}
	return v
}
