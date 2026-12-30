package compliance

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestParentTreeValue pins the keys a structure parent tree answers: of
// duplicates the first entry a depth-first read meets, those below a /Kids array
// two nodes share or a cycle, those of a tree 70 levels deep, and keys written
// as references or past the int range.
func TestParentTreeValue(t *testing.T) {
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
			ref := ast.PdfIndirectRef{ObjectNum: tree.root}
			found := 0
			for key := -2; key <= 80; key++ {
				got, complete := parentTreeValue(context.Background(), doc, ref, key)
				if !complete {
					t.Errorf("key %d: the tree was not read whole", key)
				}
				if got != nil {
					found++
				}
			}
			if first, _ := parentTreeValue(context.Background(), doc, ref, 1); tree.name == "duplicates" && first != ast.PdfString("b") {
				t.Errorf("key 1 = %v, want the first entry", first)
			}
			if found != tree.keys {
				t.Errorf("found %d keys, want %d", found, tree.keys)
			}
		})
	}
}
