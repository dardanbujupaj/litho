package semantics

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestResolveThreads_SharedRing pins that a bead several articles lead to is
// read into the first one alone, and that an article keeps the beads of its own
// that come before one: as many articles as beads, all on one ring, would
// otherwise hold the square of what the file does.
func TestResolveThreads_SharedRing(t *testing.T) {
	t.Parallel()

	const n = 3000
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /Threads 4 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"",                                     // the articles
		"<< /P 3 0 R /N 6 0 R /R [0 0 1 1] >>", // leads into the ring
	}
	articles := "[ "
	for i := range n {
		objs = append(objs, fmt.Sprintf("<< /P 3 0 R /N %d 0 R /R [0 0 9 9] >>", 6+(i+1)%n))
		articles += fmt.Sprintf("%d 0 R ", 6+n+i)
	}
	for range n {
		objs = append(objs, "<< /F 6 0 R >>")
	}
	objs[3] = articles + fmt.Sprintf("%d 0 R ]", 6+2*n)
	objs = append(objs, "<< /F 5 0 R >>")

	threads, err := ResolveThreads(context.Background(), openBytes(t, efPDF(objs...)))
	if err != nil {
		t.Fatal(err)
	}
	if len(threads) != n+1 {
		t.Fatalf("%d articles, want %d", len(threads), n+1)
	}
	page := ast.PdfIndirectRef{ObjectNum: 3}
	if first := threads[0].Beads; len(first) != n || slices.ContainsFunc(first, func(b Bead) bool { return b.PageRef != page }) {
		t.Errorf("the first article holds %d beads, want the ring of %d", len(first), n)
	}
	for i, thread := range threads[1:n] {
		if len(thread.Beads) != 0 {
			t.Fatalf("article %d holds %d beads of the first one", i+1, len(thread.Beads))
		}
	}
	if last := threads[n].Beads; len(last) != 1 || last[0].Rect != [4]float64{0, 0, 1, 1} {
		t.Errorf("the last article holds %v, want its own bead", last)
	}
}
