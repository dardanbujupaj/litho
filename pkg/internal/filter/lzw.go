package filter

import "io"

// lzwReader is a custom LZW decoder that supports both EarlyChange=1 (standard)
// and EarlyChange=0 (legacy PDF) modes. Go's compress/lzw widens its codes only
// as EarlyChange=0 does, so it misreads a standard stream.
//
// PDF LZW uses MSB-first bit packing and a literal width of 8 (codes 0–255),
// with ClearTable=256, EOD=257, and the first user code at 258.
type lzwReader struct {
	src         io.Reader
	earlyChange int

	// Bit-reading state.
	bits  uint64 // accumulator
	nBits uint   // number of valid bits in the accumulator

	// Dictionary. Each entry stores the prefix code and suffix byte.
	// The full string is reconstructed by walking the prefix chain. An entry's
	// length is at most one more than the number of entries added, so it fits
	// 16 bits, as its prefix code does.
	prefix [lzwMaxCode + 1]uint16
	suffix [lzwMaxCode + 1]byte
	first  [lzwMaxCode + 1]byte   // first byte of each entry's string
	length [lzwMaxCode + 1]uint16 // cached decoded length for each entry

	nextCode  int // next code to assign
	codeWidth int // current code bit-width (9..12)

	// Decode state.
	prevCode int // previous code (-1 means none)
	// pending holds the output bytes not yet consumed by Read: the end of a
	// string too long for what was left of the caller's buffer, kept in spill.
	pending []byte
	spill   [lzwMaxCode + 1]byte
	// one receives the source's next byte: an array local to readCode would be
	// allocated for every byte, the source being an interface.
	one [1]byte
	err error
	// eod reports that the data ended with the EOD code, rather than where
	// its bytes ran out.
	eod bool
}

const (
	lzwClearCode = 256
	lzwEODCode   = 257
	lzwFirstCode = 258
	lzwMaxWidth  = 12
	lzwMaxCode   = 1<<lzwMaxWidth - 1
	lzwNoCode    = -1
)

// newLZWReader creates a custom LZW decoder. earlyChange is the stream's
// /EarlyChange, which is not validated: 1 widens the code one code early, 0 at
// the width boundary, and another value moves that point as maybeWiden
// computes it. Under a value whose point is never met, the code keeps its width.
// No value makes Read panic.
func newLZWReader(src io.Reader, earlyChange int) *lzwReader {
	r := &lzwReader{
		src:         src,
		earlyChange: earlyChange,
	}
	// The literals are never written again: entries start at lzwFirstCode.
	for i := range 256 {
		r.suffix[i] = byte(i)
		r.first[i] = byte(i)
		r.length[i] = 1
	}
	r.reset()
	return r
}

// reset empties the dictionary down to the 258 base entries.
func (r *lzwReader) reset() {
	r.nextCode = lzwFirstCode
	r.codeWidth = 9
	r.prevCode = lzwNoCode
}

// readCode reads the next variable-width code from the MSB-first bit stream.
func (r *lzwReader) readCode() (int, error) {
	for r.nBits < uint(r.codeWidth) { //nolint:gosec // codeWidth is 9–12
		_, err := r.src.Read(r.one[:])
		if err != nil {
			return 0, err
		}
		r.bits = r.bits<<8 | uint64(r.one[0])
		r.nBits += 8
	}

	r.nBits -= uint(r.codeWidth)                            //nolint:gosec // codeWidth is 9–12
	code := int(r.bits>>r.nBits) & ((1 << r.codeWidth) - 1) //nolint:gosec // fits int: masked to codeWidth bits
	return code, nil
}

// emit writes the byte string of the given code to out, whose length is that
// of the string.
func (r *lzwReader) emit(out []byte, code int) {
	c := code
	for i := len(out) - 1; i >= 0; i-- {
		out[i] = r.suffix[c]
		c = int(r.prefix[c])
	}
}

// addEntry adds a new dictionary entry: the string for prevCode + the given suffix byte.
func (r *lzwReader) addEntry(prevCode int, suffixByte byte) {
	if r.nextCode > lzwMaxCode {
		return
	}
	r.prefix[r.nextCode] = uint16(prevCode) //nolint:gosec // a code, at most lzwMaxCode
	r.suffix[r.nextCode] = suffixByte
	r.first[r.nextCode] = r.first[prevCode]
	r.length[r.nextCode] = r.length[prevCode] + 1
	r.nextCode++
	r.maybeWiden()
}

// Read implements io.Reader. It decodes codes until p is full or the data
// stops. An error that follows bytes is returned by the next call.
func (r *lzwReader) Read(p []byte) (int, error) {
	n := copy(p, r.pending)
	r.pending = r.pending[n:]

	// With n at 0, one string is decoded even for an empty p.
	for r.err == nil && len(r.pending) == 0 && (n == 0 || n < len(p)) {
		code, err := r.decode()
		if err != nil {
			r.err = err
			break
		}
		if code == lzwClearCode {
			continue
		}
		size := int(r.length[code])
		if size <= len(p)-n {
			r.emit(p[n:n+size], code)
			n += size
			continue
		}
		r.pending = r.spill[:size]
		r.emit(r.pending, code)
		c := copy(p[n:], r.pending)
		r.pending = r.pending[c:]
		n += c
	}

	if n == 0 {
		return 0, r.err
	}
	return n, nil
}

// decode reads the next code and updates the dictionary with it. It returns
// the code whose string comes next in the output, or lzwClearCode, which has
// none. At the EOD code it returns io.EOF.
func (r *lzwReader) decode() (int, error) {
	code, err := r.readCode()
	if err != nil {
		return 0, err
	}

	switch {
	case code == lzwClearCode:
		r.reset()
		return code, nil

	case code == lzwEODCode:
		r.eod = true
		return 0, io.EOF

	case r.prevCode == lzwNoCode:
		// First code after init or ClearTable: must be a literal.
		if code >= lzwFirstCode {
			return 0, ErrLZWNonLiteralAfterClear
		}

	case code < r.nextCode:
		r.addEntry(r.prevCode, r.first[code])

	case code == r.nextCode:
		// Special case: code not yet in dictionary.
		// The string is prevString + prevString[0].
		r.addEntry(r.prevCode, r.first[r.prevCode])

	default:
		return 0, ErrLZWCodeOutOfRange
	}
	r.prevCode = code
	return code, nil
}

// maybeWiden increases the code width, up to lzwMaxWidth bits, when nextCode
// equals (1<<codeWidth) - earlyChange. The widening point matches the encoder's
// view of the dictionary, so the bit reader stays aligned with the
// encoder's bitstream:
//
//	EarlyChange=1 (standard): widen at nextCode == (1<<codeWidth) - 1
//	EarlyChange=0 (legacy):   widen at nextCode == (1<<codeWidth)
//
// Reference implementations (Adobe's LZW, libtiff, Poppler, MuPDF) and the
// PDF EarlyChange convention all use this formula. An off-by-one here
// misaligns reads against the encoded bitstream once nextCode crosses the
// width boundary, and the decoder typically silently terminates on the
// first garbage code that decodes as EOD (257).
func (r *lzwReader) maybeWiden() {
	if r.codeWidth < lzwMaxWidth && r.nextCode == (1<<r.codeWidth)-r.earlyChange {
		r.codeWidth++
	}
}
