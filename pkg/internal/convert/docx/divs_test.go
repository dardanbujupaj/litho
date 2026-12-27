package docx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestDivs checks that the paragraphs and tables of an HTML division are
// set in by its margins and those of the divisions around it (ECMA-376
// Part 1, 17.15.2.8, 17.3.1.10 and 17.4.9), over their own indents, and
// that the paragraphs of its table cells are not set in again.
func TestDivs(t *testing.T) {
	t.Parallel()
	web := `<w:webSettings ` + nsDecl + `><w:divs><w:div w:id="1"><w:marLeft w:val="750"/><w:marRight w:val="150"/>` +
		`<w:divsChild><w:div w:id="2"><w:marLeft w:val="100"/><w:marRight w:val="0"/></w:div></w:divsChild></w:div></w:divs></w:webSettings>`
	para := func(div, ind string) string {
		return `<w:p><w:pPr>` + ind + div + `</w:pPr><w:r><w:t>a</w:t></w:r></w:p>`
	}
	outer, inner := `<w:divId w:val="1"/>`, `<w:divId w:val="2"/>`
	b := build(t, para("", "")+para(outer, "")+para(inner, `<w:ind w:left="200"/>`)+para(`<w:divId w:val="3"/>`, "")+
		`<w:tbl><w:tblPr><w:tblW w:w="2000" w:type="dxa"/></w:tblPr><w:tblGrid><w:gridCol w:w="2000"/></w:tblGrid>`+
		`<w:tr><w:trPr>`+outer+`</w:trPr><w:tc>`+para(outer, "")+`</w:tc></w:tr></w:tbl>`+para("", ""),
		map[string]string{"word/webSettings.xml": web})
	margins := func(n *layout.Node) [2]float64 {
		return [2]float64{n.Style.Margin[css.Left].Value, n.Style.Margin[css.Right].Value}
	}
	ps := role(b.root, "P")
	if len(ps) != 6 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	for i, want := range [][2]float64{{}, {37.5, 7.5}, {52.5, 7.5}, {}, {}, {}} {
		if got := margins(ps[i]); got != want {
			t.Errorf("paragraph %d: margins %v, want %v", i, got, want)
		}
	}
	tables := find(b.root, func(n *layout.Node) bool { return n.Style != nil && n.Style.Display == css.Table })
	if len(tables) != 1 || tables[0].Style.Margin[css.Left].Value != 37.5 {
		t.Errorf("%d tables, left margin %v", len(tables), tables[0].Style.Margin[css.Left])
	}
}

// TestNumber_WingdingsDisc checks that a bullet of the Wingdings character
// "l" draws a disc and is tagged as one.
func TestNumber_WingdingsDisc(t *testing.T) {
	t.Parallel()
	if got, ok := mapSymbolText("\uf06c", "Wingdings"); got != "\u26ab" || !ok {
		t.Errorf("label %q, %v", got, ok)
	}
	if got := numberingSystem("bullet", "\u26ab"); got != numberingSystem("bullet", "\u2022") {
		t.Errorf("numbering %v", got)
	}
}
