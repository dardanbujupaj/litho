package document

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// sparseObjectNumberPDF builds a small document whose objects carry numbers far
// above the file's byte length. The trailer /Size is deliberately wrong, so the
// object numbers themselves are the only truth about how high the file reaches.
//
// # Corpus evidence
//
//   - pdfjs issue4573.pdf: the shape this fixture reproduces, including the
//     wrong trailer /Size 9.
func sparseObjectNumberPDF() []byte {
	const (
		catalogNum = 8797
		pagesNum   = 8798
		pageNum    = 8799
	)

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := map[int]int{}

	write := func(num int, body string) {
		offs[num] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", num, body)
	}
	write(catalogNum, fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesNum))
	write(pagesNum, fmt.Sprintf("<< /Type /Pages /Count 1 /Kids [%d 0 R] >>", pageNum))
	write(pageNum, fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 200 50] >>", pagesNum))

	start := buf.Len()
	buf.WriteString("xref\n0 1\n0000000000 65535 f \n")
	for _, num := range []int{catalogNum, pagesNum, pageNum} {
		fmt.Fprintf(&buf, "%d 1\n%010d 00000 n \n", num, offs[num])
	}
	// /Size 9 is wrong: the objects run to 8799. A reader that believes it
	// cannot reach the page tree.
	fmt.Fprintf(&buf, "trailer\n<< /Size 9 /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", catalogNum, start)
	return buf.Bytes()
}

// TestHighestObjectNumberCountsSparseNumbers pins that an object numbered above
// the file's byte length still counts.
//
// An object number is a sparse identifier, not an index (ISO 32000-1, 7.3.10),
// so a short file may number its objects high. Bounding the number by the byte
// length dropped them. An allocator seeded from that hands out numbers that
// collide with objects already in the bytes, and the incremental trailer went
// out with a /Size below the page tree, which poppler then could not resolve.
//
// # Corpus evidence
//
//   - pdfjs issue4573.pdf: 8474 bytes reaching object 8801, for which litho
//     answered 380.
func TestHighestObjectNumberCountsSparseNumbers(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := sparseObjectNumberPDF()
	doc, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}

	if got := doc.FileSize(); got >= 8799 {
		t.Fatalf("fixture is %d bytes, too large to exercise the bound", got)
	}
	if got := doc.HighestObjectNumber(ctx); got < 8799 {
		t.Errorf("HighestObjectNumber = %d, want at least 8799: an allocator seeded"+
			" from a lower number overwrites objects the file already defines", got)
	}
}

// highNumberPDF returns a document whose page is object pageNum, stored in an
// object stream or on its own, and whose cross-reference stream also lists the
// object bogusNum at an offset that holds no object.
func highNumberPDF(pageNum, bogusNum int, compressed bool) []byte {
	page := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 50] >>"
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	var offs []int
	write := func(num int, body string) {
		offs = append(offs, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", num, body)
	}
	write(1, "<< /Type /Catalog /Pages 2 0 R >>")
	write(2, fmt.Sprintf("<< /Type /Pages /Count 1 /Kids [%d 0 R] >>", pageNum))
	entry := []byte{2, 0, 3, 0}
	if compressed {
		header := fmt.Sprintf("%d 0 ", pageNum)
		write(3, fmt.Sprintf("<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n%s%s\nendstream",
			len(header), len(header)+len(page), header, page))
	} else {
		write(3, "null")
		at := buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", pageNum, page)
		entry = []byte{1, byte(at >> 8), byte(at), 0}
	}
	entries := []byte{0, 0, 0, 0}
	for _, off := range offs {
		entries = append(entries, 1, byte(off>>8), byte(off), 0)
	}
	entries = append(entries, entry...)
	entries = append(entries, 1, 0, 5, 0)
	start := buf.Len()
	fmt.Fprintf(&buf, "4 0 obj\n<< /Type /XRef /Size 5 /Root 1 0 R /W [1 2 1] /Index [0 4 %d 1 %d 1] /Length %d >>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n",
		pageNum, bogusNum, len(entries), entries, start)
	return buf.Bytes()
}

// TestObjectNumberPastTheObjectCountOfTheFormat asserts that an object the
// bytes hold is read whatever its number, and that new objects are numbered
// above it, while an entry that leads to no object counts for nothing.
func TestObjectNumberPastTheObjectCountOfTheFormat(t *testing.T) {
	t.Parallel()

	for _, compressed := range []bool{false, true} {
		for _, pageNum := range []int{maxTrailerObjectCount, maxTrailerObjectCount + 1, 1 << 30} {
			data := highNumberPDF(pageNum, pageNum+5, compressed)
			doc, err := NewDocument(t.Context(), bytes.NewReader(data), int64(len(data)), nil)
			if err != nil {
				t.Fatalf("NewDocument: %v", err)
			}
			if doc.Rebuilt {
				t.Fatal("the cross-reference stream was not read")
			}
			page, err := doc.Resolve(t.Context(), ast.PdfIndirectRef{ObjectNum: pageNum})
			if _, ok := page.(ast.PdfDict); err != nil || !ok {
				t.Errorf("page %d, compressed %t: got %v, %v, want its dictionary", pageNum, compressed, page, err)
			}
			if got := doc.HighestObjectNumber(t.Context()); got != pageNum {
				t.Errorf("page %d, compressed %t: HighestObjectNumber = %d, want the page's number", pageNum, compressed, got)
			}
		}
	}
	for _, num := range []int{-1, math.MaxInt32} {
		if objectNumberFits(num) {
			t.Errorf("object number %d was accepted: no number is left above it", num)
		}
	}
}
