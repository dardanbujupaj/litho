package document

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestSharedTrees_ReadOnce pins that as many lookups as a tree has nodes cost
// its length once: their product takes hours, in a file of a few megabytes.
func TestSharedTrees_ReadOnce(t *testing.T) {
	t.Parallel()
	const size = 50_000
	head := []string{
		"<< /Type /Catalog /Pages 2 0 R /Names << /Dests 4 0 R >> >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"null",
	}
	chain := func(format, last string) []string {
		objs := head
		for i := range size {
			objs = append(objs, fmt.Sprintf(format, i+5))
		}
		return append(objs, last)
	}
	root := ast.PdfIndirectRef{ObjectNum: 4}

	for _, tt := range []struct {
		name string
		objs []string
		// lookup is one of the reads, and reports whether it answered right.
		lookup func(ctx context.Context, doc *Document, i int) bool
	}{
		{"name tree", chain("<< /Kids [%d 0 R] >>", "<< /Names [(last) 7] >>"), func(ctx context.Context, doc *Document, i int) bool {
			v, err := LookupNameTree(ctx, doc, root, fmt.Sprint(i))
			return v == nil && err == nil
		}},
		{"named destination", chain("<< /Kids [%d 0 R] >>", "<< /Names [(last) [3 0 R /Fit]] >>"), func(ctx context.Context, doc *Document, _ int) bool {
			arr, err := ResolveNamedDest(ctx, doc, "last")
			return len(arr) == 2 && err == nil
		}},
		{"number tree", chain("<< /Kids [%d 0 R] >>", "<< /Nums [-1 7] >>"), func(ctx context.Context, doc *Document, i int) bool {
			v, err := LookupNumberTree(ctx, doc, root, i-1)
			return (v != nil) == (i == 0) && err == nil
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			doc := objsDoc(t, tt.objs...)
			for i := range size {
				ok := tt.lookup(ctx, doc, i)
				if ctx.Err() != nil {
					t.Fatalf("%d of %d lookups before the deadline", i, size)
				}
				if !ok {
					t.Fatalf("lookup %d is wrong", i)
				}
			}
		})
	}
}

// TestTreeIndexes_AnswerAsSearches pins that a lookup answers the same from the
// index of a tree as from a search of it, on trees that break ISO 32000-1,
// 7.9.6 and 7.9.7: /Limits that leave out keys below them, keys listed twice,
// values that are no destination, and nodes that do not read.
func TestTreeIndexes_AnswerAsSearches(t *testing.T) {
	t.Parallel()
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"null",
		"<< /Kids [5 0 R 6 0 R 7 0 R 8 0 R 5 0 R] >>",
		"<< /Limits [(b) (c)] /Names [(a) [1] (b) [2] (c) 9] /Nums [1 (one) 2 (two)] >>",
		"<< /Limits [(a) (z)] /Kids [9 0 R << /Names [(c) << /D [4] >> (e) null] /Nums [3 (three) (x) 4] >>] >>",
		"<< /Names [(a) [5] (b) [6] (f) [7]] /Nums [2 (again) 5 (five)] >>",
		"<< /Names 1 0 R /Kids 4 0 R >>",
		"<< /Limits [(m) (n)] /Names [(b) [8] (m) [9] (o) [10]] >>",
	}
	broken := append(append([]string{}, objs[:7]...), "[not a node]", objs[8])
	for _, objs := range [][]string{objs, broken} {
		for _, root := range []ast.PdfObject{
			ast.PdfIndirectRef{ObjectNum: 4},
			ast.PdfDict{"Kids": ast.PdfArray{ast.PdfIndirectRef{ObjectNum: 6}, ast.PdfIndirectRef{ObjectNum: 5}}},
		} {
			ctx := context.Background()
			searched, indexed := objsDoc(t, objs...), objsDoc(t, objs...)
			indexed.trees.steps.Store(maxLookupSteps + 1)
			for _, key := range []string{"a", "b", "c", "e", "f", "m", "o", "q", "a", "e", "q"} {
				for _, dest := range []bool{false, true} {
					want, wantErr := lookupNameTree(ctx, searched, root, key, dest)
					got, err := lookupNameTree(ctx, indexed, root, key, dest)
					if !reflect.DeepEqual(got, want) || (err == nil) != (wantErr == nil) {
						t.Errorf("root %v, key %q, destination %v: %v, %v from the index; want %v, %v", root, key, dest, got, err, want, wantErr)
					}
				}
			}
			for key := range 7 {
				want, wantErr := LookupNumberTree(ctx, searched, root, key)
				got, err := LookupNumberTree(ctx, indexed, root, key)
				if !reflect.DeepEqual(got, want) || (err == nil) != (wantErr == nil) {
					t.Errorf("root %v, key %d: %v, %v from the index; want %v, %v", root, key, got, err, want, wantErr)
				}
			}
			if len(indexed.trees.names) != 1 || len(indexed.trees.numbers) != 1 {
				t.Errorf("%d and %d indexes, want one of each", len(indexed.trees.names), len(indexed.trees.numbers))
			}
		}
	}
}

// TestTreeReads_PastDamage pins that a name or number tree is read past a node,
// a leaf array and a /Kids array that do not read, and that what they hold is
// not passed over without an error.
func TestTreeReads_PastDamage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	doc := objsDoc(t,
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
		"<< /Kids [4 0 R << /Names 7 /Nums 7 >> << /Kids 7 >> << /Names [(last) [2 0 R /Fit]] /Nums [9 [2 0 R /Fit]] >>] >>",
		"[not a node]",
	)
	root := ast.PdfIndirectRef{ObjectNum: 3}

	if v, err := LookupNameTree(ctx, doc, root, "last"); v == nil || err != nil {
		t.Errorf("LookupNameTree = %v, %v, want the entry", v, err)
	}
	if v, err := searchNameTree(ctx, doc, root, "last"); len(v) != 2 || err != nil {
		t.Errorf("searchNameTree = %v, %v, want the destination", v, err)
	}
	if v, err := LookupNumberTree(ctx, doc, root, 9); v == nil || err != nil {
		t.Errorf("LookupNumberTree = %v, %v, want the entry", v, err)
	}
	if v, err := LookupNameTree(ctx, doc, root, "absent"); v != nil || err == nil {
		t.Errorf("LookupNameTree of an absent key = %v, %v, want an error", v, err)
	}
	if v, err := LookupNumberTree(ctx, doc, root, 1); v != nil || err == nil {
		t.Errorf("LookupNumberTree of an absent key = %v, %v, want an error", v, err)
	}
	names, numbers := 0, 0
	if err := WalkNameTree(ctx, doc, root, func(string, ast.PdfObject) { names++ }); err == nil || names != 1 {
		t.Errorf("WalkNameTree reached %d entries, %v; want 1 and an error", names, err)
	}
	if err := WalkNumberTree(ctx, doc, root, func(int) {}, func(int, ast.PdfObject) { numbers++ }); err == nil || numbers != 1 {
		t.Errorf("WalkNumberTree reached %d entries, %v; want 1 and an error", numbers, err)
	}
}
