package document

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

// TestValidateEndobjFormat_SupersededObjectBytes pins that the endobj format
// check judges only the object it was given.
//
// The scan window ends at the next offset the cross-reference table lists, and
// an incremental update can leave that far past the object: a superseded
// definition keeps its bytes in the file but loses its xref entry, so the
// window runs on through it and the backward scan finds the dead object's
// "endobj".
//
// # Corpus evidence
//
//   - pdfjs issue15096.pdf: supersedes object 264, whose abandoned copy ends
//     "endobj " (a space, not an EOL), and litho reported that against object
//     263 under ISO 19005-2 §6.1.9 t1. veraPDF, which reads only the object in
//     use, reports nothing.
func TestValidateEndobjFormat_SupersededObjectBytes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Object 2 is defined twice: an abandoned copy whose endobj is followed by
	// a space, then the copy the xref points at, which is well formed.
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := map[int]int{}

	offs[1] = buf.Len()
	buf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 3 0 R >>\nendobj\n")

	// The superseded copy of object 2. Its offset is deliberately not recorded.
	buf.WriteString("2 0 obj\n<< /Superseded true >>\nendobj \n")

	offs[2] = buf.Len()
	buf.WriteString("2 0 obj\n<< /Superseded false >>\nendobj\n")

	offs[3] = buf.Len()
	buf.WriteString("3 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n")

	xref := buf.Len()
	buf.WriteString("xref\n0 4\n0000000000 65535 f\r\n")
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)

	data := buf.Bytes()
	doc, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}

	// Object 1's window reaches the superseded copy of object 2, because the
	// next listed offset is the live copy well past it.
	if v := doc.validateEndobjFormat(ctx, int64(offs[1]), 1); len(v) != 0 {
		t.Errorf("object 1 reported %v; the defect belongs to a superseded object 2", v)
	}
	if v := doc.validateEndobjFormat(ctx, int64(offs[2]), 2); len(v) != 0 {
		t.Errorf("the live object 2 is well formed, got %v", v)
	}
}

// TestValidateEndobjFormat_StillReportsOwnDefect pins that narrowing the window
// did not silence the rule: an object whose own endobj lacks its EOL marker is
// still reported (ISO 19005-2 §6.1.9 t1, ISO 32000-1 7.5.5).
func TestValidateEndobjFormat_StillReportsOwnDefect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	one := buf.Len()
	buf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj \n")
	two := buf.Len()
	buf.WriteString("2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n")
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 3\n0000000000 65535 f\r\n%010d 00000 n\r\n%010d 00000 n\r\n", one, two)
	fmt.Fprintf(&buf, "trailer\n<< /Size 3 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)

	data := buf.Bytes()
	doc, err := NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	v := doc.validateEndobjFormat(ctx, int64(one), 1)
	if len(v) != 1 || !strings.Contains(v[0].Error(), "not followed by EOL") {
		t.Errorf("violations = %v, want the object's own missing EOL", v)
	}
}

// TestEndobjScanEndsAtTheNextHeader pins which endobj the scan judges: the last
// before the header of another object, wherever the chunks of the scan end.
func TestEndobjScanEndsAtTheNextHeader(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, data string
		want       endobjScan
	}{
		{"one object only", "1 0 obj\n<< >>\nendobj\n", endobjScan{true, '\n', '\n', false}},
		{"nothing follows", "1 0 obj\n<< >> endobj", endobjScan{true, ' ', 0, true}},
		{"no endobj", "1 0 obj\n<< >>\n2 0 obj\n", endobjScan{}},
		{"a following header", "1 0 obj\n<< >>\nendobj\n2 0 obj\n<< >> endobj ", endobjScan{true, '\n', '\n', false}},
		{"spaces before the header", "1 0 obj\n<< >>\nendobj \r\n12 0 obj\n<< >>\r", endobjScan{true, '\n', ' ', false}},
		// Digits inside stream data must not end the scan: only a header that
		// follows an endobj counts.
		{"a header in a stream", "1 0 obj\n<< >>\nstream\n9 0 obj junk\nendstream endobj\n", endobjScan{true, ' ', '\n', false}},
		{"a keyword in a stream", "1 0 obj\n<< >>\nstream\n(endobj)\nendstream\nendobj\n", endobjScan{true, '\n', '\n', false}},
		{"a keyword and digits in a stream", "1 0 obj\n<< >>\nstream\n(endobj 9 0 o\nendstream\rendobj\n", endobjScan{true, '\r', '\n', false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for pad := range len(tc.data) + 2 {
				// The first chunk ends pad bytes into the data.
				before := strings.Repeat("%", scanChunkSize-pad)
				data := before + tc.data
				if pad == 0 {
					data = tc.data
				}
				var got endobjScan
				if err := scanFile(t.Context(), strings.NewReader(data), int64(len(data)), got.visit); err != nil {
					t.Fatal(err)
				}
				if got != tc.want {
					t.Errorf("cut at %d: the scan gives %+v, want %+v", pad, got, tc.want)
				}
			}
		})
	}
}

// TestValidateEndobjFormat_LongObject asserts that the endobj of an object of
// any length is judged, and that objects the table misplaces cannot each have
// the file read to its end.
func TestValidateEndobjFormat_LongObject(t *testing.T) {
	t.Parallel()

	stream := "<< /Length 300000 >>\nstream\n" + strings.Repeat("x", 300000) + "\nendstream endobj\n"
	data := limitsDocBytes("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>", stream)
	read := &countingReader{ReaderAt: bytes.NewReader(data)}
	doc, err := NewDocument(t.Context(), read, int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := doc.XRefEntry(3)
	// limitsDocBytes writes an endobj of its own after the stream's, which the
	// scan reads as the end.
	data[bytes.LastIndex(data, []byte("\nendobj"))] = ' '
	if v := doc.ValidateObjectHeaderFormat(t.Context(), entry.Offset, 3); len(v) != 1 || !strings.Contains(v[0].Error(), "not preceded by EOL") {
		t.Errorf("violations = %v, want the EOL missing before endobj", v)
	}

	read.bytes = 0
	doc.validateEndobjFormat(t.Context(), entry.Offset+3, 3)
	if read.bytes > 2*unboundedEndobjScanBytes {
		t.Errorf("an object the table misplaces had %d bytes read, want %d at most", read.bytes, unboundedEndobjScanBytes)
	}
}
