package mutations

import (
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestStampsOfARunFollowTheContentsThePagesShare pins that the pages a stamp
// finds sharing a /Contents object are those that share it then, after any
// stamps of the run before it: on pages of their own, on some of the pages
// sharing one object, on all of them, and on a page object the list holds
// twice.
func TestStampsOfARunFollowTheContentsThePagesShare(t *testing.T) {
	t.Parallel()
	page := func(contents string) string {
		return "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Contents " + contents + " >>"
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 40 {
		ctx, doc, alloc := openObjects(t, []string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [5 0 R 6 0 R 7 0 R 8 0 R 9 0 R 10 0 R 11 0 R] /Count 7 >>",
			"<< /Length 4 >>\nstream\nq Q \nendstream",
			"<< /Length 4 >>\nstream\nq Q \nendstream",
			page("3 0 R"), page("3 0 R"), page("3 0 R"), page("4 0 R"), page("4 0 R"), page("[3 0 R 4 0 R]"),
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] >>",
		})
		catalog, err := document.ResolveCatalog(ctx, doc)
		if err != nil {
			t.Fatal(err)
		}
		pages, err := document.ResolvePages(ctx, doc, catalog)
		if err != nil {
			t.Fatal(err)
		}
		pages = append(pages, pages[rng.IntN(len(pages))])
		run := NewEditRun()
		var stamped [][]int
		for range 5 {
			nums := rng.Perm(len(pages))[:1+rng.IntN(len(pages))]
			for i := range nums {
				nums[i]++
			}
			stamped = append(stamped, nums)
			if err := run.StampText(ctx, alloc, doc, pages, TextStampOptions{Text: "x", X: 10, Y: 10}, nums); err != nil {
				t.Fatal(err)
			}
			got, want := run.contents.members, new(pagesOfContents).of(ctx, alloc, pages)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("after stamps on %v, the pages of each /Contents object are %v, want %v", stamped, got, want)
			}
		}
	}
}
