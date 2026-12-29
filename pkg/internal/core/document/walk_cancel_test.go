package document

import (
	"bytes"
	"context"
	"reflect"
	"testing"
)

// TestDocument_KeepsNothingOfACancelledWalk pins that a walk of the document
// whose answer is kept, and that its context ends at any of its checks, leaves
// the next call to walk again: what a cancelled walk missed must not stand for
// the document.
func TestDocument_KeepsNothingOfACancelledWalk(t *testing.T) {
	kid := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 10 10] /Missing [9 0 R << /A 12 0 R >>] >>"
	tests := map[string]struct {
		data []byte
		walk func(ctx context.Context, doc *Document) any
	}{
		"direct kids": {
			data: buildDestPDF("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Count 1 /Kids ["+kid+"] >>"),
			walk: promotedAfter,
		},
		"direct root": {
			data: buildDestPDF("<< /Type /Catalog /Pages << /Type /Pages /Count 1 /Kids [2 0 R] >> >>", "<< /Type /Page /MediaBox [0 0 10 10] >>"),
			walk: promotedAfter,
		},
		"undefined references": {
			data: buildDestPDF("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Count 1 /Kids [3 0 R] >>", kid),
			walk: func(ctx context.Context, doc *Document) any { return *doc.UndefinedReferences(ctx) },
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			open := func() *Document {
				doc, err := NewDocument(context.Background(), bytes.NewReader(tt.data), int64(len(tt.data)), nil)
				if err != nil {
					t.Fatalf("NewDocument: %v", err)
				}
				// The walk parses the objects rather than reading what
				// opening cached.
				doc.resetParsedObjectCaches()
				return doc
			}
			want := tt.walk(context.Background(), open())
			if reflect.ValueOf(want).IsZero() {
				t.Fatal("the walk of the whole document finds nothing")
			}
			for after := int64(0); ; after++ {
				doc := open()
				ctx := &expiringContext{Context: context.Background(), after: after}
				tt.walk(ctx, doc)
				if ctx.checks.Load() <= after {
					return
				}
				if got := tt.walk(context.Background(), doc); !reflect.DeepEqual(got, want) {
					t.Errorf("after a walk ended after %d checks: got %v, want %v", after, got, want)
				}
			}
		})
	}
}

// promotedAfter returns what [Document.PromoteDirectKids] staged. A call ctx
// ends reports it, which the caller looks for in ctx.
func promotedAfter(ctx context.Context, doc *Document) any {
	_ = doc.PromoteDirectKids(ctx)
	return doc.PromotedObjects()
}
