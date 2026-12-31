package document

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestPageBeads_SharedRing pins that a bead several articles lead to is read
// into the first one alone, and that an article keeps the beads of its own that
// come before one: as many articles as beads, all on one ring, would otherwise
// hold the square of what the file does.
func TestPageBeads_SharedRing(t *testing.T) {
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

	data := limitsDocBytes(objs...)
	doc, err := NewDocument(context.Background(), bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatal(err)
	}
	beads := doc.PageBeads(context.Background(), &Page{Ref: ast.PdfIndirectRef{ObjectNum: 3}})
	if len(beads) != n+1 {
		t.Fatalf("%d beads, want each of the %d once", len(beads), n+1)
	}
	if last := beads[n]; last.Rect != [4]float64{0, 0, 1, 1} {
		t.Errorf("the last article holds %v, want its own bead", last)
	}
	// Each page of a file asks for its own beads.
	if again := doc.PageBeads(context.Background(), &Page{Ref: ast.PdfIndirectRef{ObjectNum: 3}}); &again[0] != &beads[0] {
		t.Error("the articles are read again")
	}
	if other := doc.PageBeads(context.Background(), &Page{Ref: ast.PdfIndirectRef{ObjectNum: 2}}); other != nil {
		t.Errorf("another page holds %v, want nothing", other)
	}
}
