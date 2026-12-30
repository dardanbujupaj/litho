package mutations

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
)

// inheritedValueObjs returns a one-page document whose widget takes its type
// and value from the root field, levels fields above it counting itself.
func inheritedValueObjs(levels int) []string {
	const root = 5
	objs := []string{
		fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [%d 0 R] /DA (/Helv 10 Tf 0 g) >> >>", root),
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R] >>",
		fmt.Sprintf("<< /Type /Annot /Subtype /Widget /Rect [10 10 210 30] /P 3 0 R /FT /Tx /Parent %d 0 R >>", root+levels-2),
	}
	for i := range levels - 1 {
		kid, above := root+i+1, fmt.Sprintf("/Parent %d 0 R", root+i-1)
		if i == 0 {
			above = "/V (inherited)"
		}
		if i == levels-2 {
			kid = 4
		}
		objs = append(objs, fmt.Sprintf("<< /T (f%d) %s /Kids [%d 0 R] >>", i, above, kid))
	}
	return objs
}

// TestFieldValueInheritedFromAfar pins that a value stated by an ancestor field
// is drawn by a flatten, found by a scrub and kept by a split up to the depth
// the listing of the form reads, and that a widget past it is refused by each:
// it would leave without its value, keep the text to remove, or lose its field.
func TestFieldValueInheritedFromAfar(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		levels int
		deep   bool
	}{{fieldname.MaxTreeDepth + 1, false}, {fieldname.MaxTreeDepth + 2, true}} {
		t.Run(fmt.Sprint(tt.levels), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()

			doc, alloc := newMutationDoc(t, rawPDF(inheritedValueObjs(tt.levels)))
			err := FlattenForm(ctx, alloc, doc)
			if deep := errors.Is(err, fieldname.ErrFormTooLarge) && errors.Is(err, ErrFlattenIncomplete); deep != tt.deep || (err != nil) != tt.deep {
				t.Errorf("flatten: %v, refused %v, want %v", err, deep, tt.deep)
			}
			if err == nil {
				drawn := false
				for _, obj := range alloc.Pending() {
					stream, isStream := obj.(ast.PdfStream)
					if !isStream {
						continue
					}
					if data, err := doc.DecodeStream(ctx, stream); err == nil && bytes.Contains(data, []byte("inherited")) {
						drawn = true
					}
				}
				if !drawn {
					t.Error("the flatten draws no value")
				}
			}

			doc, alloc = newMutationDoc(t, rawPDF(inheritedValueObjs(tt.levels)))
			scrubbed, err := ScrubFormFieldValues(ctx, alloc, doc, []string{"inherited"})
			if deep := errors.Is(err, fieldname.ErrFormTooLarge); deep != tt.deep {
				t.Errorf("scrub: %v, refused %v, want %v", err, deep, tt.deep)
			}
			if err == nil && len(scrubbed) == 0 {
				t.Error("the scrub leaves the value")
			}

			doc, _ = newMutationDoc(t, rawPDF(inheritedValueObjs(tt.levels)))
			catalog, err := document.ResolveCatalog(ctx, doc)
			if err != nil {
				t.Fatal(err)
			}
			pages, err := document.ResolvePages(ctx, doc, catalog)
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			err = Split(ctx, doc, NewSplitSource(doc, pages), []int{1}, &out, "", false, CompactOptions{}, DefaultSplitBookmarkConfig(), nil, nil)
			if deep := errors.Is(err, fieldname.ErrFormTooLarge); deep != tt.deep {
				t.Errorf("split: %v, refused %v, want %v", err, deep, tt.deep)
			}
			if err == nil && !bytes.Contains(out.Bytes(), []byte("/AcroForm")) {
				t.Error("the split loses the form")
			}
		})
	}
}

// TestFieldLocks_AnyDepth pins that a lock reaches, and is found on, a field
// however deep it nests: a field it leaves writable is one the signature says is
// not.
func TestFieldLocks_AnyDepth(t *testing.T) {
	const last = 4 + deepNodes
	first := ast.PdfArray{ast.PdfIndirectRef{ObjectNum: 4}}
	doc := deepDoc(t, nil, "<< /T (f) /Kids [%d 0 R] >>",
		"<< /T (last) /FT /Sig /V << /Type /Sig /Reference [<< /TransformMethod /FieldMDP /TransformParams << /Action /All >> >>] >> >>")

	atAnyDepth(t, func(ctx context.Context) {
		locks, err := signatureLocks(ctx, nil, doc, first)
		if err != nil || len(locks) != 1 {
			t.Errorf("signatureLocks: %d locks, %v; want the last field's", len(locks), err)
		}
	})
	_, alloc := newMutationDoc(t, rawPDF([]string{"<< /Type /Catalog >>"}))
	atAnyDepth(t, func(ctx context.Context) {
		if _, err := lockFields(ctx, alloc, doc, first, ast.PdfDict{"Action": ast.PdfName("All")}, ast.PdfIndirectRef{ObjectNum: 1}); err != nil {
			t.Error(err)
		}
	})
	locked, _ := alloc.Pending()[last].(ast.PdfDict)
	if flags, _ := locked["Ff"].(ast.PdfInt); flags&1 == 0 {
		t.Errorf("the last field is %v, want it read-only", locked)
	}
}

// TestPruneFieldKids_AnyDepth pins that a widget of a page that goes leaves its
// field however deep the field nests.
func TestPruneFieldKids_AnyDepth(t *testing.T) {
	const last = 4 + deepNodes
	for _, format := range []string{"<< /Kids [%d 0 R] >>", "<< /Kids [%[1]d 0 R %[1]d 0 R] >>"} {
		doc := deepDoc(t, nil, format, "<< /Kids [2 0 R 3 0 R] >>")
		overrides := make(map[int]ast.PdfObject)
		atAnyDepth(t, func(ctx context.Context) {
			pruneFieldKids(ctx, nil, doc, ast.PdfIndirectRef{ObjectNum: 4}, map[int]bool{3: true}, overrides, make(map[int]bool))
		})
		kept, _ := overrides[last].(ast.PdfDict)
		if kids, _ := kept["Kids"].(ast.PdfArray); len(kids) != 1 {
			t.Errorf("/Kids %s: the last field keeps %v, want one kid", format, overrides[last])
		}
	}
}
