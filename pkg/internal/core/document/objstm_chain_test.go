package document

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// chainedObjStmDoc opens a document whose objects 1 to 3 are its catalog, its
// page tree and object body, written plainly, and whose object 4 is the
// cross-reference stream. That stream says that each object from 5 on, last
// included, is the first in the object stream holder names for it.
func chainedObjStmDoc(t *testing.T, body string, last int, holder func(num int) int) *Document {
	t.Helper()
	var buf, entries bytes.Buffer
	entry := func(kind byte, field int) {
		entries.WriteByte(kind)
		entries.Write(binary.BigEndian.AppendUint32(nil, uint32(field))) //nolint:gosec // An offset or a number of a small test file.
		entries.WriteByte(0)
	}
	entry(0, 0)
	buf.WriteString("%PDF-1.7\n")
	for i, o := range []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>", body} {
		entry(1, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xrefAt := buf.Len()
	entry(1, xrefAt)
	for num := 5; num <= last; num++ {
		entry(2, holder(num))
	}
	fmt.Fprintf(&buf, "4 0 obj\n<< /Type /XRef /Size %d /W [1 4 1] /Root 1 0 R /Length %d >>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n",
		last+1, entries.Len(), entries.String(), xrefAt)
	doc, err := NewDocument(context.Background(), bytes.NewReader(buf.Bytes()), int64(buf.Len()), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	return doc
}

// storing is the object stream that stores body as object num.
func storing(num int, body string) string {
	header := fmt.Sprintf("%d 0 ", num)
	return fmt.Sprintf("<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n%s%s\nendstream", len(header), len(header)+len(body), header, body)
}

// TestResolve_ChainedObjectStreams pins that object streams the index says are
// stored in one another, as many as it has entries, take no goroutine stack and
// that each object of the chain fails without another walk of it, whether the
// chain ends on an object that is no stream or on itself.
func TestResolve_ChainedObjectStreams(t *testing.T) {
	const last = 50_000
	for name, tc := range map[string]struct {
		end  int
		want error
	}{
		"ends on a dictionary": {end: 1},
		"ends on itself":       {end: 5, want: ErrCircularRef},
		"ends on no object":    {end: last + 1, want: ErrObjectNotFound},
	} {
		for _, ctx := range []context.Context{context.Background(), OpenedObjectsOnly(context.Background())} {
			t.Run(name, func(t *testing.T) {
				doc := chainedObjStmDoc(t, "null", last, func(num int) int {
					if num == last {
						return tc.end
					}
					return num + 1
				})
				testlimit.Stack(t, 8<<20, func() {
					if _, err := doc.Resolve(ctx, ast.PdfIndirectRef{ObjectNum: 5}); err == nil || !errors.Is(err, tc.want) && tc.want != nil {
						t.Errorf("object 5: %v, want %v", err, tc.want)
					}
				})
				if t.Failed() {
					return
				}
				for num := 5; num <= last; num++ {
					if _, err := doc.Resolve(ctx, ast.PdfIndirectRef{ObjectNum: num}); err == nil {
						t.Fatalf("object %d resolves", num)
					} else if len(err.Error()) > 500 {
						t.Fatalf("object %d fails with %d bytes: %.500s", num, len(err.Error()), err)
					}
				}
			})
		}
	}
}

// TestResolve_ObjectStreamInObjectStream pins that an object stream stored in
// another is read, though ISO 32000-1, 7.5.7 stores no stream in one.
func TestResolve_ObjectStreamInObjectStream(t *testing.T) {
	t.Parallel()
	doc := chainedObjStmDoc(t, storing(5, storing(6, storing(7, "(deep)"))), 7, func(num int) int {
		if num == 5 {
			return 3
		}
		return num - 1
	})
	obj, err := doc.Resolve(context.Background(), ast.PdfIndirectRef{ObjectNum: 7})
	if err != nil || obj != ast.PdfString("deep") {
		t.Errorf("object 7 = %v, %v, want (deep)", obj, err)
	}
}
