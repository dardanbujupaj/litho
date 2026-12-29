package filter

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// predictorParams holds the parameters extracted from a /DecodeParms dictionary
// for predictor-based un-filtering.
type predictorParams struct {
	Predictor        int
	Columns          int
	Colors           int
	BitsPerComponent int
}

// extractPredictorParams reads predictor parameters from a DecodeParms dictionary.
// Returns nil if no predictor processing is needed (predictor <= 1 or absent).
func extractPredictorParams(parms ast.PdfDict) *predictorParams {
	if parms == nil {
		return nil
	}

	predictor := 1 // default: no prediction
	if p, ok := parms["Predictor"]; ok {
		predictor = pdfInt(p)
	}
	if predictor <= 1 {
		return nil
	}

	columns := 1
	if c, ok := parms["Columns"]; ok {
		columns = pdfInt(c)
	}

	colors := 1
	if c, ok := parms["Colors"]; ok {
		colors = pdfInt(c)
	}

	bpc := 8
	if b, ok := parms["BitsPerComponent"]; ok {
		bpc = pdfInt(b)
	}

	return &predictorParams{
		Predictor:        predictor,
		Columns:          columns,
		Colors:           colors,
		BitsPerComponent: bpc,
	}
}

// pdfInt extracts an integer value from a PDF object.
func pdfInt(obj ast.PdfObject) int {
	switch v := obj.(type) {
	case ast.PdfInt:
		return intconv.Clamp(v)
	case ast.PdfReal:
		return int(v)
	default:
		return 0
	}
}

// applyPredictor reverses the predictor encoding on decompressed data.
func applyPredictor(data []byte, params *predictorParams) ([]byte, error) {
	if params == nil {
		return data, nil
	}

	switch {
	case params.Predictor == 2:
		return applyTIFFPredictor(data, params)
	case params.Predictor >= 10 && params.Predictor <= 15:
		return applyPNGPredictor(data, params)
	default:
		return nil, fmt.Errorf("unsupported predictor value: %d", params.Predictor)
	}
}

// applyPNGPredictor reverses PNG-style predictors (10–15).
// Each row is prefixed with a single filter-type byte, followed by the
// filtered sample bytes. The row width (in bytes) is derived from Columns,
// Colors, and BitsPerComponent.
//
// Data that ends inside a row keeps the bytes that row holds: its filter
// byte and the samples after it are reversed as a whole row's would be, and
// the output stops where the data does. ISO 32000-1, 7.4.4.4 says nothing of
// a partial row, and poppler 26.09.0, PDFium 4.30.0 and MuPDF 1.26.4 all
// reverse it; dropping it loses the last samples of an image whose data holds
// them.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_200_200172.pdf: Im1's Flate data holds 2,390 whole rows
//     at the /BitsPerComponent 1 its /DecodeParms state and 45 bytes of the
//     next, which hold the 44 samples that complete the 8-bit image. Dropped,
//     they read as short data, and a redaction that blanks the image writes
//     them back black.
//   - All corpora: 20 single-Flate streams under a PNG predictor end inside a
//     row, every one an image of govdocs thread_000_000146.pdf or
//     thread_200_200172.pdf whose partial row holds what it lacked; no
//     cross-reference or object stream does.
func applyPNGPredictor(data []byte, params *predictorParams) ([]byte, error) {
	pixelBits, ok := intconv.Mul(params.Colors, params.BitsPerComponent)
	_, rowBytes, err := predictorRow(params)
	if !ok || err != nil || rowBytes == math.MaxInt {
		return nil, fmt.Errorf("%w: rows of %d columns of %d colors past the platform's int", ErrUnsupportedPredictor, params.Columns, params.Colors)
	}
	// Rounded up by parts: pixelBits+7 can pass int.
	bytesPerPixel := max(pixelBits/8+(pixelBits%8+7)/8, 1)
	stride := rowBytes + 1 // +1 for the filter-type byte

	if stride <= 1 {
		return data, nil
	}

	numRows := len(data) / stride
	// A partial row with at least one sample after its filter byte.
	tail := 0
	if rem := len(data) - numRows*stride; rem > 1 { // fits int: numRows = len(data)/stride: numRows*stride <= len(data)
		tail = rem - 1
		numRows++
	}
	if numRows == 0 {
		return data, nil
	}
	if numRows == 1 && tail > 0 {
		// Data shorter than one row is reversed over the samples it holds:
		// every filter reads a sample's left neighbours and the row above,
		// none to its right, so they come out as over the whole row, and
		// what is held stays within the stream's own decoded bytes however
		// many /Columns its parameters state.
		rowBytes, tail = tail, 0
	}

	// The whole rows lie within len(data), but one more for the partial row
	// can pass a 32-bit int.
	size, ok := intconv.Mul(numRows, rowBytes)
	if !ok {
		return nil, fmt.Errorf("%w: rows of %d columns of %d colors past the platform's int", ErrUnsupportedPredictor, params.Columns, params.Colors)
	}
	result := make([]byte, size)
	// The row above the first one is all zeros.
	prevRow := make([]byte, rowBytes)

	for row := range numRows {
		srcOff := row * stride
		if srcOff >= len(data) {
			break
		}

		filterType := data[srcOff]
		srcRow := data[srcOff+1:]
		// A partial final row is reversed over the samples it holds: no
		// filter reads to the right of the sample it writes.
		n := min(len(srcRow), rowBytes)

		dstOff := row * rowBytes
		curRow := result[dstOff : dstOff+n]

		unpredictPNGRow(curRow, srcRow[:n], prevRow[:n], bytesPerPixel, filterType)

		prevRow = curRow
	}

	if tail > 0 {
		// Only the samples the data holds are output.
		result = result[:(numRows-1)*rowBytes+tail] // fits int: numRows-1 whole rows of stride > rowBytes lie within len(data)
	}
	return result, nil
}

// unpredictPNGRow writes into curRow the row srcRow holds under the PNG
// filter filterType, whose previous row is prevRow and whose samples are
// bytesPerPixel bytes apart. curRow, srcRow and prevRow have the same
// length. An unknown filter type reads as None.
//
// The filters that read a left neighbour run one byte of the pixel at a time
// along the row, holding that neighbour: read back from curRow, each byte
// waits for it to be stored, and these loops are the cost of the decoding.
// Their index is compared unsigned, so that a step past a 32-bit int ends
// them.
func unpredictPNGRow(curRow, srcRow, prevRow []byte, bytesPerPixel int, filterType byte) {
	n := len(curRow)
	srcRow, prevRow = srcRow[:n], prevRow[:n]
	step := min(bytesPerPixel, n)

	switch filterType {
	case 1: // Sub
		for first := range step {
			left := byte(0)
			for i := first; uint(i) < uint(n); i += step {
				left += srcRow[i]
				curRow[i] = left
			}
		}

	case 2: // Up
		for i, s := range srcRow {
			curRow[i] = s + prevRow[i]
		}

	case 3: // Average
		for first := range step {
			left := byte(0)
			for i := first; uint(i) < uint(n); i += step {
				left = srcRow[i] + byte((int(left)+int(prevRow[i]))/2) //nolint:gosec // Average is always 0-255
				curRow[i] = left
			}
		}

	case 4: // Paeth
		for first := range step {
			left, upLeft := byte(0), byte(0)
			for i := first; uint(i) < uint(n); i += step {
				up := prevRow[i]
				left = srcRow[i] + paethPredictor(left, up, upLeft)
				curRow[i] = left
				upLeft = up
			}
		}

	default:
		// None, and any unknown filter type (best-effort).
		copy(curRow, srcRow)
	}
}

// paethPredictor implements the Paeth predictor function from the PNG spec:
// of a, b and c, the one nearest a + b - c, ties going to a, then to b.
func paethPredictor(a, b, c byte) byte {
	// The three distances, written without a + b - c so that the function is
	// small enough to be inlined into the loops that call it for every byte.
	da, db := int(b)-int(c), int(a)-int(c)
	pa, pb, pc := abs(da), abs(db), abs(da+db)

	if pa <= min(pb, pc) {
		return a
	} else if pb <= pc {
		return b
	}
	return c
}

// abs returns the absolute value of an int. Written with max, it costs the
// inliner less than a test of its sign, which paethPredictor needs.
func abs(x int) int {
	return max(x, -x)
}

// applyTIFFPredictor reverses TIFF Predictor 2 (horizontal differencing).
// Each sample in a row is stored as the difference from the previous sample.
func applyTIFFPredictor(data []byte, params *predictorParams) ([]byte, error) {
	numSamples, rowBytes, err := predictorRow(params)
	if err != nil {
		return nil, err
	}
	if rowBytes == 0 {
		return data, nil
	}
	if params.Columns < 0 || params.Colors < 0 {
		// The samples of such a layout fall outside its rows.
		return nil, fmt.Errorf("%w: rows of %d columns of %d colors at %d bits", ErrUnsupportedPredictor, params.Columns, params.Colors, params.BitsPerComponent)
	}

	result := make([]byte, len(data))
	copy(result, data)

	switch params.BitsPerComponent {
	case 8:
		for off := 0; off <= len(result)-rowBytes; off += rowBytes {
			row := result[off : off+rowBytes]
			// One component at a time, holding the sample to the left, as
			// unpredictPNGRow does. The unsigned comparison ends a step
			// past a 32-bit int.
			for first := range params.Colors {
				left := byte(0)
				for i := first; uint(i) < uint(len(row)); i += params.Colors {
					left += row[i]
					row[i] = left
				}
			}
		}
		return result, nil

	case 16:
		// 16-bit samples are two big-endian bytes. Difference them as
		// uint16 so the carry crosses the byte boundary: a byte-wise
		// difference loses it and corrupts the high byte.
		for off := 0; off <= len(result)-rowBytes; off += rowBytes {
			row := result[off : off+rowBytes]
			for i := params.Colors; i < numSamples; i++ {
				ci, pi := i*2, (i-params.Colors)*2
				cur := uint16(row[ci])<<8 | uint16(row[ci+1])
				prev := uint16(row[pi])<<8 | uint16(row[pi+1])
				v := cur + prev
				row[ci] = byte(v >> 8)     //nolint:gosec // high byte of the 16-bit horizontal difference
				row[ci+1] = byte(v & 0xff) //nolint:gosec // low byte of the 16-bit horizontal difference
			}
		}
		return result, nil

	case 1, 2, 4:
		// Sub-byte samples: operate at the bit level.
		bpc := params.BitsPerComponent
		mask := byte((1 << bpc) - 1)
		for off := 0; off <= len(result)-rowBytes; off += rowBytes {
			row := result[off : off+rowBytes]
			for i := params.Colors; i < numSamples; i++ {
				cur := BitSample(row, i, bpc, mask)
				prev := BitSample(row, i-params.Colors, bpc, mask)
				setBitSample(row, i, bpc, mask, (cur+prev)&mask)
			}
		}
		return result, nil

	default:
		// 1/2/4/8/16 are the only BitsPerComponent values PDF images use.
		// Reject anything else rather than mis-decode it.
		return nil, fmt.Errorf("%w: TIFF predictor BitsPerComponent %d", ErrUnsupportedPredictor, params.BitsPerComponent)
	}
}

// predictorRow returns the samples of one row of params' layout and the
// bytes they pack into, the last byte padded. It fails, wrapping
// [ErrUnsupportedPredictor], on a layout whose row passes int: a 32-bit
// int wraps /Columns 2^29 + 1 of 8 bits to a row of one byte, and the
// stream would be read under a wrong layout.
func predictorRow(params *predictorParams) (samples, rowBytes int, err error) {
	cols, colors, bpc := params.Columns, params.Colors, params.BitsPerComponent
	if cols < 0 || colors < 0 || bpc < 0 {
		// A negative layout's row is formed in 64-bit arithmetic on every
		// platform, and refused only where it passes int.
		s := int64(cols) * int64(colors)
		if int64(intconv.Clamp(s)) != s {
			return 0, 0, fmt.Errorf("%w: rows of %d columns of %d colors at %d bits", ErrUnsupportedPredictor, cols, colors, bpc)
		}
		r := (s*int64(bpc) + 7) / 8
		if int64(intconv.Clamp(r)) != r {
			return 0, 0, fmt.Errorf("%w: rows of %d columns of %d colors at %d bits", ErrUnsupportedPredictor, cols, colors, bpc)
		}
		return intconv.Clamp(s), intconv.Clamp(r), nil
	}
	samples, ok := intconv.Mul(cols, colors)
	whole, okWhole := intconv.Mul(samples/8, bpc)
	part, okPart := intconv.Mul(samples%8, bpc)
	if !ok || !okWhole || !okPart || whole > math.MaxInt-part/8-1 {
		return 0, 0, fmt.Errorf("%w: rows of %d columns of %d colors at %d bits", ErrUnsupportedPredictor, cols, colors, bpc)
	}
	return samples, whole + (part+7)/8, nil
}

// BitSample extracts a sub-byte sample at the given sample index.
//
// Per ISO 32000-1, 8.9.3 sub-byte samples are packed MSB-first, so the sample
// at index i begins at bit i*bpc counted from the high end of the row. Exported
// because image decoding unpacks packed samples by this same rule, and the rule
// is better stated once than restated per package.
func BitSample(row []byte, sampleIdx, bpc int, mask byte) byte {
	byteIdx, shift := samplePos(sampleIdx, bpc)
	return (row[byteIdx] >> shift) & mask
}

// UnpackSamples writes the first len(dst) samples of a packed row, of 1, 2 or
// 4 bits each as bpc says, to dst, one byte a sample, each multiplied by
// scale: 1 keeps the samples as they are, and 255 over the depth's largest
// value stretches them to 8 bits. It reads them as [BitSample] does, several
// times faster over a whole row. row holds at least len(dst) samples.
func UnpackSamples(dst, row []byte, bpc int, scale byte) {
	switch bpc {
	case 1:
		// Most 1-bit images are scans, whole pages of them, so their eight
		// samples are spread at once: each byte of ones keeps the bit its
		// sample is, then holds 1 where that bit is set.
		for len(dst) >= 8 {
			ones := uint64(row[0]) * 0x0101010101010101 & 0x0102040810204080
			ones = (ones + 0x7F7F7F7F7F7F7F7F) >> 7 & 0x0101010101010101
			binary.LittleEndian.PutUint64(dst, ones*uint64(scale))
			dst, row = dst[8:], row[1:]
		}
	case 2:
		for len(dst) >= 4 {
			b, d := row[0], dst[:4]
			d[0], d[1], d[2], d[3] = b>>6*scale, b>>4&3*scale, b>>2&3*scale, b&3*scale
			dst, row = dst[4:], row[1:]
		}
	case 4:
		for len(dst) >= 2 {
			b, d := row[0], dst[:2]
			d[0], d[1] = b>>4*scale, b&15*scale
			dst, row = dst[2:], row[1:]
		}
	}
	for i := range dst {
		dst[i] = BitSample(row, i, bpc, byte(1<<bpc-1)) * scale
	}
}

// setBitSample writes a sub-byte sample at the given sample index.
func setBitSample(row []byte, sampleIdx, bpc int, mask byte, val byte) {
	byteIdx, shift := samplePos(sampleIdx, bpc)
	row[byteIdx] = (row[byteIdx] & ^(mask << shift)) | ((val & mask) << shift)
}

// samplePos returns the byte that holds sub-byte sample i of bpc bits and
// the shift that brings it to the low bits, MSB-first. It counts whole
// bytes of eight samples first: i x bpc passes a 32-bit int for a row
// whose bytes do not.
func samplePos(i, bpc int) (byteIdx int, shift int) {
	bit := i % 8 * bpc
	return i/8*bpc + bit/8, 8 - (bit%8 + bpc)
}
