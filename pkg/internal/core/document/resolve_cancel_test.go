package document

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/xref"
)

// nestedObjects are values holding dictionaries and arrays, which a parse can
// close early, and a hex string with an odd digit count, a format violation.
var nestedObjects = []string{
	"<< /A << /B << /C 1 >> /D [ 1 << /E 2 >> 3 ] >> /F <414> /G 4 0 R >>",
	"[ [ 1 2 ] << /A [ 3 4 ] >> <414> 5 ]",
}

// cancelledResolveDocs returns openers of documents whose objects 3 and 4 are
// nestedObjects, written in the body and in an object stream already read, so
// that a context ends the parse of the object and not the stream's decoding.
func cancelledResolveDocs(t *testing.T) map[string]func() *Document {
	t.Helper()
	plain := buildDestPDF(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
	}, nestedObjects...)...)

	header := fmt.Sprintf("3 0 4 %d ", len(nestedObjects[0])+1)
	body := header + strings.Join(nestedObjects, " ")
	packed := buildDestPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"null",
		"null",
		fmt.Sprintf("<< /Type /ObjStm /N 2 /First %d /Length %d >>\nstream\n%s\nendstream", len(header), len(body), body),
	)

	open := func(data []byte) *Document {
		doc, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
		if err != nil {
			t.Fatalf("NewDocument: %v", err)
		}
		doc.SetComplianceMode(true)
		return doc
	}
	return map[string]func() *Document{
		"in the body": func() *Document { return open(plain) },
		"in an object stream": func() *Document {
			doc := open(packed)
			for i, num := range []int{3, 4} {
				doc.xrefEntries[num] = xref.XRefEntry{Type: xref.XRefTypeCompressed, ObjStmNum: 5, ObjStmIndex: i}
			}
			data, err := doc.parseObjectStream(context.Background(), 5, make(map[int]bool))
			if err != nil {
				t.Fatalf("parseObjectStream: %v", err)
			}
			doc.cacheObjStm(5, data)
			return doc
		},
	}
}

// TestResolve_KeepsNothingOfACancelledParse pins that a resolution its context
// ends at any of its checks fails with the context's error, and that the next
// resolution reads the object, and its format violations, as if the first had
// never run.
func TestResolve_KeepsNothingOfACancelledParse(t *testing.T) {
	for name, open := range cancelledResolveDocs(t) {
		for _, num := range []int{3, 4} {
			t.Run(fmt.Sprintf("object %d %s", num, name), func(t *testing.T) {
				ref := ast.PdfIndirectRef{ObjectNum: num}
				whole := open()
				want, err := whole.Resolve(context.Background(), ref)
				if err != nil {
					t.Fatalf("Resolve: %v", err)
				}
				wantViolations := len(whole.ObjectFormatViolations(num))
				if wantViolations == 0 {
					t.Fatal("the object records no format violation")
				}

				for after := int64(0); ; after++ {
					doc := open()
					ctx := &expiringContext{Context: context.Background(), after: after}
					_, err := doc.Resolve(ctx, ref)
					if ctx.checks.Load() <= after {
						if after < 5 {
							t.Fatalf("Resolve checks its context %d times, too few to end it inside a value", after)
						}
						return
					}
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Errorf("ended after %d checks: got error %v, want the context's", after, err)
					}
					got, err := doc.Resolve(context.Background(), ref)
					if err != nil {
						t.Fatalf("Resolve after a resolution ended after %d checks: %v", after, err)
					}
					if !reflect.DeepEqual(got, want) {
						t.Errorf("after a resolution ended after %d checks: got %v, want %v", after, got, want)
					}
					if n := len(doc.ObjectFormatViolations(num)); n != wantViolations {
						t.Errorf("after a resolution ended after %d checks: got %d format violations, want %d", after, n, wantViolations)
					}
				}
			})
		}
	}
}
