package document

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"io"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/core/lexer"
	"github.com/gotenberg/litho/pkg/internal/core/parser"
	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// LinearizationParams holds the parameters of a linearization dictionary, the
// first object of a linearized PDF. [NewDocument] fills it and nothing writes
// it afterwards, so [Document.Fork] shares it.
type LinearizationParams struct {
	// FileLength is the /L value: the total length of the PDF file in bytes.
	FileLength int64

	// HintStreamOffset and HintStreamLength are from the /H array.
	// They point to the primary hint stream.
	HintStreamOffset int64
	HintStreamLength int64

	// FirstPageObjNum is the /O value: the object number of the first page's
	// page object.
	FirstPageObjNum int

	// NumPages is the /N value: the total number of pages in the document.
	NumPages int

	// FirstPageEndOffset is the /E value: the offset of the end of the first
	// page.
	FirstPageEndOffset int64

	// FirstPageXRefOffset is the /T value: despite the name, the offset of the
	// white space before the first entry of the main cross-reference table, or
	// of the main cross-reference stream (ISO 32000-1, Table F.1).
	FirstPageXRefOffset int64
}

// PageOffsetEntry holds the per-page data decoded from the hint stream's
// Page Offset Hint Table. Per ISO 32000-1, Table F.3. [NewDocument] fills the
// entries and nothing writes them afterwards, so [Document.Fork] shares them.
type PageOffsetEntry struct {
	// ObjCount is the number of objects in this page's group.
	ObjCount int

	// PageLength is the total byte length of all objects in this page.
	PageLength int64

	// ContentStreamOffset is the byte offset of the page's primary content
	// stream (relative to the page group start). It is always 0: the parser
	// does not read the hint table's content stream arrays.
	ContentStreamOffset int64
}

// probeLinearization looks for a linearization dictionary starting at
// headerOffset. If found, it returns the parsed parameters; otherwise nil.
//
// headerOffset is the position of the %PDF- header, which is not always 0:
// Acrobat and litho both accept a leading prefix. Parsing from 0 reads that
// prefix instead of the dictionary, so a linearized file reads as not
// linearized.
//
// # Corpus evidence
//
//   - pdfjs issue11330.pdf: carries 27 bytes of Java serialization before its
//     header, so parsing from 0 reads it as not linearized.
//   - pdfjs issue11330.pdf: declares /L 129725 inside a 129752 byte file, so
//     comparing /L against the raw size calls the linearized file stale.
func probeLinearization(r io.ReaderAt, fileSize, headerOffset, objectLimit int64) *LinearizationParams {
	// The linearization dictionary is the very first indirect object in the
	// file, right after the %PDF-X.Y header (and an optional binary comment).
	// The standard parser handles "N G obj ... endobj".
	lex := lexer.NewLexer(ioat.NewReader(r, fileSize, headerOffset))
	p := parser.NewParser(lex).WithObjectLimit(objectLimit)

	obj, err := p.ParseObject(context.Background())
	if err != nil {
		return nil
	}

	// The linearization dict can be a plain dict or a stream object.
	var linDict ast.PdfDict
	switch v := obj.(type) {
	case ast.PdfDict:
		linDict = v
	case ast.PdfStream:
		linDict = v.Dict
	default:
		return nil
	}

	if _, ok := linDict["Linearized"]; !ok {
		return nil
	}

	params := &LinearizationParams{}

	if lObj, ok := linDict["L"]; ok {
		params.FileLength = pdfToInt64(lObj)
	}

	if hObj, ok := linDict["H"]; ok {
		if hArr, ok := hObj.(ast.PdfArray); ok && len(hArr) >= 2 {
			params.HintStreamOffset = pdfToInt64(hArr[0])
			params.HintStreamLength = pdfToInt64(hArr[1])
		}
	}

	if oObj, ok := linDict["O"]; ok {
		params.FirstPageObjNum = intconv.Clamp(pdfToInt64(oObj))
	}

	if nObj, ok := linDict["N"]; ok {
		params.NumPages = intconv.Clamp(pdfToInt64(nObj))
	}

	if eObj, ok := linDict["E"]; ok {
		params.FirstPageEndOffset = pdfToInt64(eObj)
	}

	if tObj, ok := linDict["T"]; ok {
		params.FirstPageXRefOffset = pdfToInt64(tObj)
	}

	// A stated /L must match the actual file size. A stale linearization
	// dict left over from a re-save will have a mismatched /L, indicating
	// the file is no longer truly linearized.
	//
	// The length is measured from the header, not from byte 0. ISO 32000-1,
	// F.2.2 defines /L as the length of the whole file, and a producer writes
	// it before anything is prepended, so comparing against the raw size calls
	// a prefixed linearized file stale.
	if params.FileLength > 0 && params.FileLength != fileSize-headerOffset {
		return nil
	}

	return params
}

// minBytesPerPage is the fewest bytes litho counts for a page when it bounds
// the page count a file states. Anti-DoS guard, not spec-mandated. Per ISO
// 32000-1, 7.5.4 an entry of a cross-reference table is exactly 20 bytes, and a
// page needs at least its own entry. A cross-reference stream compresses its
// entries, so such a file can hold more pages than this allows: it loses its
// hint table only.
const minBytesPerPage = 20

// parseHintStream reads and decodes the primary hint stream, then extracts the
// Page Offset Hint Table entries. limit is the stream budget the decoded hint
// stream must stay within.
func parseHintStream(r io.ReaderAt, size int64, params *LinearizationParams, limit, objectLimit int64) ([]PageOffsetEntry, error) {
	if params.HintStreamOffset <= 0 || params.HintStreamLength <= 0 {
		return nil, fmt.Errorf("invalid hint stream offsets")
	}

	// The hint stream is a regular PDF stream object at the given offset.
	lex := lexer.NewLexer(ioat.NewReader(r, size, params.HintStreamOffset))
	p := parser.NewParser(lex).WithObjectLimit(objectLimit)
	obj, err := p.ParseObject(context.Background())
	if err != nil {
		return nil, fmt.Errorf("failed to parse hint stream object: %w", err)
	}

	stream, ok := obj.(ast.PdfStream)
	if !ok {
		return nil, fmt.Errorf("hint stream at offset %d is not a stream object", params.HintStreamOffset)
	}

	decoded, err := decodeHintStreamData(context.Background(), stream, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to decode hint stream: %w", err)
	}

	// The file itself bounds the page count: a /N larger than the file could
	// hold is not a page count, whatever the hint stream says. Refusing costs
	// the hint table alone: NewDocument drops one that fails to parse and opens
	// the document without it.
	if int64(params.NumPages) > size/minBytesPerPage {
		return nil, fmt.Errorf("hint stream declares %d pages, more than a %d-byte file can hold",
			params.NumPages, size)
	}

	return parsePageOffsetTable(decoded, params.NumPages)
}

// maxHintTablePages bounds the entries the Page Offset Hint Table may claim.
// Anti-DoS guard, not spec-mandated: ISO 32000-1, Table F.3 states no ceiling,
// but the count comes from the linearization dictionary's /N and sizes an
// allocation directly. No content is lost to it: the table only tells a viewer
// which bytes to ask a server for first, and the document opens without it.
//
// A million is far past any real document and caps the table near 25 MB. It
// sits below [maxTrailerObjectCount] because a page needs at least one object.
//
// # Corpus evidence
//
//   - All corpora: the largest page count is 2322, with a median of 3.
//   - probe, pdf: without the cap, a 40-byte hint stream declaring 20,000,000
//     pages allocates 458 MB.
const maxHintTablePages = 1 << 20

// parsePageOffsetTable decodes the bit-packed Page Offset Hint Table
// (ISO 32000-1:2008, Table F.3).
//
// The table structure is:
//
//	Header (fixed fields):
//	  - Item  1: min objects per page              (32 bits)
//	  - Item  2: location of first page's objects   (32 bits)
//	  - Item  3: bits needed for obj count delta     (16 bits)
//	  - Item  4: min page length                    (32 bits)
//	  - Item  5: bits needed for page length delta   (16 bits)
//	  - Item  6: min content stream offset          (32 bits) (in the page group)
//	  - Item  7: bits needed for content offset delta (16 bits)
//	  - Item  8: min content stream length          (32 bits)
//	  - Item  9: bits needed for content length delta (16 bits)
//	  - Item 10: bits needed for shared obj ref count (16 bits)
//	  - Item 11: bits needed for shared obj ref      (16 bits)
//	  - Item 12: bits needed for numerator of fraction (16 bits)
//	  - Item 13: shared object denominator           (16 bits)
//	Per-page arrays (each N entries, bit-packed):
//	  - object count deltas       (item3 bits each)
//	  - page length deltas        (item5 bits each)
//	  ... (further arrays, not read)
func parsePageOffsetTable(data []byte, numPages int) ([]PageOffsetEntry, error) {
	// Checked before the header so a crafted count cannot reach the allocation
	// below, and so a negative one is refused rather than panicking in make.
	if numPages < 0 || numPages > maxHintTablePages {
		return nil, fmt.Errorf("hint stream declares %d pages, outside 0 to %d", numPages, maxHintTablePages)
	}
	// The header takes 36 bytes: the truncation check below catches what this
	// one lets through.
	if len(data) < 28 {
		return nil, fmt.Errorf("hint stream data too short (%d bytes)", len(data))
	}

	br := newBitReader(data)

	minObjsPerPage := intconv.Clamp(br.readBits(32))
	_ = br.readBits(32) // location of first page's objects (item 2)
	bitsObjCountDelta := intconv.Clamp(br.readBits(16))
	//nolint:gosec // 32-bit field fits in int64.
	minPageLength := int64(br.readBits(32))
	bitsPageLenDelta := intconv.Clamp(br.readBits(16))
	_ = br.readBits(32) // min content stream offset (item 6)
	_ = br.readBits(16) // bits for content offset delta (item 7)
	_ = br.readBits(32) // min content stream length (item 8)
	_ = br.readBits(16) // bits for content length delta (item 9)
	_ = br.readBits(16) // bits for shared obj ref count (item 10)
	_ = br.readBits(16) // bits for shared obj ref (item 11)
	_ = br.readBits(16) // bits for numerator of fraction (item 12)
	_ = br.readBits(16) // shared object denominator (item 13)

	if br.truncated {
		return nil, fmt.Errorf("hint stream header truncated at offset %d", br.offset)
	}

	entries := make([]PageOffsetEntry, numPages)

	for i := range numPages {
		delta := 0
		if bitsObjCountDelta > 0 {
			delta = intconv.Clamp(br.readBits(bitsObjCountDelta))
		}
		// Summed in int64: two 32-bit values pass a 32-bit int.
		entries[i].ObjCount = intconv.Clamp(int64(minObjsPerPage) + int64(delta))
	}

	// Align to byte boundary before next array.
	br.alignToByte()

	for i := range numPages {
		delta := int64(0)
		if bitsPageLenDelta > 0 {
			delta = int64(br.readBits(bitsPageLenDelta)) //nolint:gosec // Only reported: a width past 63 bits wraps a length that sizes nothing.
		}
		entries[i].PageLength = minPageLength + delta
	}

	if br.truncated {
		return nil, fmt.Errorf("hint stream page offset arrays truncated at offset %d", br.offset)
	}

	return entries, nil
}

// decodeHintStreamData returns the data of an unfiltered hint stream as stored
// and inflates a FlateDecode one to at most limit bytes. It applies the first
// filter of an array alone, and no /DecodeParms.
func decodeHintStreamData(ctx context.Context, stream ast.PdfStream, limit int64) ([]byte, error) {
	filterObj, hasFilter := stream.Dict["Filter"]
	if !hasFilter {
		return stream.Bytes(ctx)
	}

	filterName, ok := filterObj.(ast.PdfName)
	if !ok {
		if arr, ok := filterObj.(ast.PdfArray); ok && len(arr) > 0 {
			if n, ok := arr[0].(ast.PdfName); ok {
				filterName = n
			}
		}
	}

	if filterName != "FlateDecode" {
		return nil, fmt.Errorf("unsupported filter: %s", filterName)
	}

	data, err := stream.Bytes(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to read data: %w", err)
	}
	return decompressFlate(data, limit)
}

// decompressFlate decompresses FlateDecode (zlib) data of at most limit bytes.
// The hint stream is decoded with this zlib reader rather than through the
// filter package, so the stream budget is applied here: ISO 32000-1, Annex F
// puts no bound on the hint stream, and a few megabytes of FlateDecode data
// can expand into gigabytes (see limits.DefaultMaxStreamBytes). A hint table
// costs a few bits per page and per shared object, so the budget sits orders
// of magnitude above any hint stream a real document carries.
func decompressFlate(data []byte, limit int64) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	limited := io.LimitReader(r, limit+1)
	_, copyErr := io.Copy(&buf, limited)
	if closeErr := r.Close(); closeErr != nil {
		return nil, fmt.Errorf("failed to close zlib reader: %w", closeErr)
	}
	if int64(buf.Len()) > limit {
		return nil, fmt.Errorf("%w of %d bytes", filter.ErrDecompressionBomb, limit)
	}
	if copyErr != nil && copyErr != io.EOF && copyErr != io.ErrUnexpectedEOF {
		return nil, copyErr
	}
	return buf.Bytes(), nil
}

// pdfToInt64 returns the value of a PdfInt or PdfReal, and 0 for any other
// object.
func pdfToInt64(obj ast.PdfObject) int64 {
	switch v := obj.(type) {
	case ast.PdfInt:
		return int64(v)
	case ast.PdfReal:
		return int64(v)
	}
	return 0
}

// bitReader reads individual bits from a byte slice, MSB first.
type bitReader struct {
	data      []byte
	offset    int  // current byte offset
	bit       int  // current bit within the byte (0=MSB, 7=LSB)
	truncated bool // set when a read hits the end of data prematurely
}

func newBitReader(data []byte) *bitReader {
	return &bitReader{data: data}
}

// readBits reads n bits and returns them as a uint64. If the underlying
// data is exhausted before all n bits are read, the result contains
// only the bits that were available and br.truncated is set to true.
func (br *bitReader) readBits(n int) uint64 {
	var result uint64
	for range n {
		if br.offset >= len(br.data) {
			br.truncated = true
			return result
		}
		bit := (br.data[br.offset] >> (7 - br.bit)) & 1
		result = (result << 1) | uint64(bit)
		br.bit++
		if br.bit > 7 {
			br.bit = 0
			br.offset++
		}
	}
	return result
}

// alignToByte advances to the start of the next byte boundary.
func (br *bitReader) alignToByte() {
	if br.bit > 0 {
		br.bit = 0
		br.offset++
	}
}
