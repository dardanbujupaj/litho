package mutations

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// samePageMembershipPDF builds a page drawing "SECRET" at y=500 under /OC
// /M: a visible copy when visible is set, else one a membership dictionary
// over a group that is off hides (ISO 32000-1, 8.11.2.2, Table 99: AnyOn).
func samePageMembershipPDF(visible bool) []byte {
	off := "/D << /OFF [6 0 R] >>"
	if visible {
		off = "/D << >>"
	}
	page := "/OC /M BDC BT /F1 12 Tf 100 500 Td (SECRET) Tj ET EMC"
	return objsPDF(
		"<< /Type /Catalog /Pages 2 0 R /OCProperties << /OCGs [6 0 R] "+off+" >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] "+
			"/Resources << /Font << /F1 5 0 R >> /Properties << /M 7 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(page), page),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /OCG /Name (L) >>",
		"<< /Type /OCMD /OCGs [6 0 R] >>",
	)
}

// TestSplitSamePageCopies_MembershipHiddenCopyKeepsItsHit pins that a copy
// a membership dictionary hides is not tolerated as visible text: the
// renderer does not draw it, so it is no copy a reader sees.
func TestSplitSamePageCopies_MembershipHiddenCopyKeepsItsHit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hit := TokenHit{ObjectNum: 4, Token: "SECRET", Where: "stream"}
	regions := map[int][][4]float64{1: {{100, 690, 200, 720}}}
	for _, tc := range []struct {
		visible   bool
		tolerated int
	}{{visible: true, tolerated: 1}, {visible: false, tolerated: 0}} {
		doc, page, alloc := bakeDoc(t, samePageMembershipPDF(tc.visible))
		copies, rest, err := SplitSamePageCopies(ctx, alloc, doc, []*document.Page{page}, regions, []TokenHit{hit})
		if err != nil {
			t.Fatalf("visible=%v: SplitSamePageCopies: %v", tc.visible, err)
		}
		if len(copies) != tc.tolerated || len(rest) != 1-tc.tolerated {
			t.Errorf("visible=%v: copies %+v, rest %+v; want %d tolerated", tc.visible, copies, rest, tc.tolerated)
		}
	}
}

// samePageEdgePDF builds a page drawing "SECRET" in 12-point Helvetica from
// x on the left of a Letter page: its "S" advances 8 units.
func samePageEdgePDF(x float64) []byte {
	return samePageTextPDF(fmt.Sprintf("BT /F1 12 Tf %g 500 Td (SECRET) Tj ET", x))
}

// samePageTextPDF builds a Letter page of the given content, whose font /F1 is
// Helvetica.
func samePageTextPDF(page string) []byte {
	return objsPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(page), page),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	)
}

// TestSplitSamePageCopies_CopyAtTheCropBoxEdge pins how the crop box decides
// a copy: one whose every glyph shows at least in part, the "S" cut by the
// left edge, is visible text a reader sees and is tolerated; one whose "S"
// lies wholly off the page keeps its hit, as text off the page always did.
func TestSplitSamePageCopies_CopyAtTheCropBoxEdge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hit := TokenHit{ObjectNum: 4, Token: "SECRET", Where: "stream"}
	regions := map[int][][4]float64{1: {{300, 690, 400, 720}}}
	for _, tc := range []struct {
		x         float64
		tolerated int
	}{{x: 100, tolerated: 1}, {x: -3, tolerated: 1}, {x: -10, tolerated: 0}} {
		doc, page, alloc := bakeDoc(t, samePageEdgePDF(tc.x))
		copies, rest, err := SplitSamePageCopies(ctx, alloc, doc, []*document.Page{page}, regions, []TokenHit{hit})
		if err != nil {
			t.Fatalf("x=%g: SplitSamePageCopies: %v", tc.x, err)
		}
		if len(copies) != tc.tolerated || len(rest) != 1-tc.tolerated {
			t.Errorf("x=%g: copies %+v, rest %+v; want %d tolerated", tc.x, copies, rest, tc.tolerated)
		}
	}
}

// TestSplitSamePageCopies_BoxesEachOfManyWords finds the boxes of thousands of
// words a page draws, each where it draws it and one of them twice, in the time
// of one reading of the page's operators and not of one for each word.
func TestSplitSamePageCopies_BoxesEachOfManyWords(t *testing.T) {
	const n = 3000
	var page strings.Builder
	var hits []TokenHit
	page.WriteString("BT /F1 2 Tf ")
	for i := range n + 1 {
		word := fmt.Sprintf("W%dX", 10_000+i%n)
		fmt.Fprintf(&page, "1 0 0 1 %d %d Tm (%s) Tj\n", 10+i%50*10, 10+i/50*5, word)
		if i < n {
			hits = append(hits, TokenHit{ObjectNum: 4, Token: word, Where: "stream"})
		}
	}
	page.WriteString("ET")
	doc, p, alloc := bakeDoc(t, samePageTextPDF(page.String()))
	start := time.Now()
	copies, rest, err := SplitSamePageCopies(t.Context(), alloc, doc, []*document.Page{p}, map[int][][4]float64{1: {{0, 700, 612, 720}}}, hits)
	took := time.Since(start)
	if err != nil || len(copies) != n || len(rest) != 0 {
		t.Fatalf("%d copies, %d hits left, %v, want %d copies", len(copies), len(rest), err, n)
	}
	for i, c := range copies {
		at := []int{i}
		if i == 0 {
			at = append(at, n)
		}
		if c.Hit != hits[i] || len(c.Boxes) != len(at) {
			t.Fatalf("copy %d = %+v, want %d boxes of %s", i, c, len(at), hits[i].Token)
		}
		for k, j := range at {
			x, y := float64(10+j%50*10), float64(10+j/50*5)
			if b := c.Boxes[k]; b[0] < x-1 || b[2] > x+10 || b[1] < y-1 || b[3] > y+3 {
				t.Fatalf("%s is boxed at %v, want it at %g, %g", c.Hit.Token, b, x, y)
			}
		}
	}
	if took > testlimit.Duration(2*time.Second) {
		t.Errorf("found in %v", took)
	}
}
