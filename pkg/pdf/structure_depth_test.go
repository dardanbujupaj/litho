package pdf

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
)

// nestedRolesPDF is [nestedElementsPDF] with the roles of roles in turn, and an
// H1 at the bottom.
func nestedRolesPDF(depth int, roles ...string) []byte {
	return nestedElementsPDF(depth, func(i int) string {
		if i == depth-1 {
			return "H1"
		}
		return roles[i%len(roles)]
	})
}

// nestedElementsPDF is a tagged page whose text sits under depth structure
// elements, each the only kid of the one before. role gives the role of each.
func nestedElementsPDF(depth int, role func(i int) string) []byte {
	const cs = "/P <</MCID 0>> BDC BT /F1 12 Tf 72 700 Td (innermost) Tj ET EMC\n"
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 6 0 R /MarkInfo << /Marked true >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> " +
			"/Contents 5 0 R /StructParents 0 >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(cs), cs),
		"<< /Type /StructTreeRoot /K 7 0 R >>",
	}
	for i := range depth - 1 {
		objs = append(objs, fmt.Sprintf("<< /S /%s /K [%d 0 R] >>", role(i), len(objs)+2))
	}
	return buildPDF(append(objs, fmt.Sprintf("<< /S /%s /Pg 3 0 R /K 0 >>", role(depth-1))))
}

// TestReader_ExtractMarkdownDeepStructure pins that the text under a structure
// tree of [document.MaxTreeDepth] levels is written, whatever the levels are,
// within the stack, and that marks nested past a bound add nothing to it.
func TestReader_ExtractMarkdownDeepStructure(t *testing.T) {
	for _, roles := range [][]string{
		{"Div"}, {"P"}, {"H1"}, {"BlockQuote"}, {"L"}, {"L", "LI", "LBody"}, {"Table"}, {"Table", "TR", "TD"}, {"Strong", "Em"}, {"Figure"},
	} {
		t.Run(strings.Join(roles, " "), func(t *testing.T) {
			r := openBytes(t, nestedRolesPDF(document.MaxTreeDepth, roles...))
			testlimit.Stack(t, 64<<20, func() {
				got, err := r.ExtractMarkdown(context.Background(), nil)
				if err != nil {
					t.Fatal(err)
				}
				if n := strings.Count(got, "innermost"); n != 1 || len(got) > 2000 {
					t.Errorf("the text is written %d times in %d bytes, want once in 2000 or less", n, len(got))
				}
				if roles[0] == "Div" && got != "# innermost\n" {
					t.Errorf("got %q, want the heading the structure makes of it", got)
				}
			})
		})
	}

	r := openBytes(t, nestedRolesPDF(document.MaxTreeDepth+1, "Div"))
	if got, err := r.ExtractMarkdown(context.Background(), nil); !errors.Is(err, ErrMalformedPDF) || !document.IsTreeTooDeep(err) {
		t.Errorf("one level more: %q, %v; want the structure tree refused", got, err)
	}
}

// TestReader_ExtractFormulasDeepStructure pins that a formula is found however
// deep it sits, and its content however deep it sits in it, and that formulas
// holding one another past a bound are refused.
func TestReader_ExtractFormulasDeepStructure(t *testing.T) {
	const depth = 100_000
	for _, tt := range []struct {
		name string
		role func(i int) string
	}{
		{"formula below", func(i int) string { return map[bool]string{true: "Formula", false: "Div"}[i == depth-1] }},
		{"content below", func(i int) string { return map[bool]string{true: "Formula", false: "Div"}[i == 0] }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := openBytes(t, nestedElementsPDF(depth, tt.role))
			testlimit.Stack(t, 64<<20, func() {
				got, err := r.ExtractFormulas(context.Background())
				if err != nil || len(got) != 1 || len(got[0].Content) != 1 || got[0].Content[0].Page != 1 {
					t.Errorf("formulas %+v, %v; want one with the content of page 1", got, err)
				}
			})
		})
	}

	r := openBytes(t, nestedRolesPDF(depth, "Formula"))
	if got, err := r.ExtractFormulas(context.Background()); !errors.Is(err, ErrMalformedPDF) {
		t.Errorf("formulas in formulas: %d, %v; want them refused", len(got), err)
	}
}
