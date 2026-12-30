package compliance

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestParentTreeValue_IndexAnswersAsLookup pins that a parent tree answers
// every key, present or absent, the same from the values a validation run read
// once and from a lookup of its own: on duplicate keys, where the first entry
// a depth-first read meets wins, on a /Kids array two nodes share, on a cycle,
// on a tree 70 levels deep, and on keys written as references or past the int
// range.
func TestParentTreeValue_IndexAnswersAsLookup(t *testing.T) {
	t.Parallel()
	deep := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>"}
	// Objects 3 to 72 chain 70 levels down, each holding its depth as a key.
	for n := 3; n <= 72; n++ {
		kids := ""
		if n < 72 {
			kids = fmt.Sprintf(" /Kids [%d 0 R]", n+1)
		}
		deep = append(deep, fmt.Sprintf("<< /Nums [%d (d%d)]%s >>", n, n, kids))
	}
	trees := []struct {
		name string
		objs []string
		root int
		keys int // among -2 to 80
	}{
		{"duplicates", []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [] /Count 0 >>",
			"<< /Nums [0 (a) 1 (b) 1 (b2)] /Kids [4 0 R 5 0 R << /Nums [3 (direct) 7 (g)] >>] >>",
			"<< /Nums [1 (c) 2 (d)] >>",
			"<< /Nums [2 (e) 3 (f) 6 0 R (ref) 99999999999999999999 (huge)] /Kids [3 0 R] >>",
			"4",
		}, 3, 6},
		{"shared kids array", []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [] /Count 0 >>",
			"<< /Kids 4 0 R >>",
			"[<< /Kids 4 0 R >> << /Kids 4 0 R /Nums [1 (x)] >> << /Nums [0 [5 0 R]] >>]",
			"<< /Type /Filespec /F (a.txt) >>",
		}, 3, 2},
		{"70 levels", deep, 3, 70},
	}
	for _, tree := range trees {
		t.Run(tree.name, func(t *testing.T) {
			t.Parallel()
			doc, _ := objsDocPDF(t, tree.objs...)
			ctx := withParentTreeIndexes(context.Background(), doc)
			ref := ast.PdfIndirectRef{ObjectNum: tree.root}
			found := 0
			for key := -2; key <= 80; key++ {
				got, gotComplete := parentTreeValue(ctx, doc, ref, key)
				want, wantComplete := parentTreeValue(context.Background(), doc, ref, key)
				if fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) || !gotComplete || !wantComplete {
					t.Errorf("key %d: index (%#v, %v), lookup (%#v, %v)", key, got, gotComplete, want, wantComplete)
				}
				if got != nil {
					found++
				}
			}
			if found != tree.keys {
				t.Errorf("found %d keys, want %d", found, tree.keys)
			}
		})
	}
}

// TestParentTreeValues_ReadOnceAcrossGoroutines pins that the check groups
// of a run, asking for one tree at once, share one read, and that a run of
// another document, or a tree written directly, gets none.
func TestParentTreeValues_ReadOnceAcrossGoroutines(t *testing.T) {
	t.Parallel()
	doc, _ := objsDocPDF(t,
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"<< /Nums [0 (a)] >>",
	)
	ctx := withParentTreeIndexes(context.Background(), doc)
	ref := ast.PdfIndirectRef{ObjectNum: 3}
	root, err := document.ResolveDict(ctx, doc, ref)
	if err != nil {
		t.Fatal(err)
	}
	reads := make([]map[int]ast.PdfObject, 8)
	var wg sync.WaitGroup
	for i := range reads {
		wg.Go(func() { reads[i] = parentTreeValues(ctx, doc, ref, root) })
	}
	wg.Wait()
	for i, values := range reads {
		if values == nil || reflect.ValueOf(values).Pointer() != reflect.ValueOf(reads[0]).Pointer() {
			t.Fatalf("goroutine %d got %p, want the shared %p", i, values, reads[0])
		}
	}
	if parentTreeValues(ctx, doc, root, root) != nil {
		t.Error("a tree written directly is kept")
	}
	other, _ := objsDocPDF(t, "<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>", "<< /Nums [0 (a)] >>")
	if parentTreeValues(ctx, other, ref, root) != nil {
		t.Error("the run of one document keeps a tree of another")
	}
}
