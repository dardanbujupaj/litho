package docx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestMath_InlineAndDisplay lays an m:oMath out as a replaced box on its
// line's baseline, and an m:oMathPara as a block of its own justified as
// its m:jc says, each a Formula with the equation's tokens as its
// alternate description (ECMA-376 Part 1, 22.1.2.77 and 22.1.2.78).
func TestMath_InlineAndDisplay(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:t>Let </w:t></w:r><m:oMath><m:r><w:rPr><w:sz w:val="28"/></w:rPr><m:t>x=1</m:t></m:r></m:oMath></w:p>` +
		`<w:p><m:oMathPara><m:oMathParaPr><m:jc m:val="left"/></m:oMathParaPr><m:oMath><m:f><m:num><m:r><m:t>a</m:t></m:r></m:num>` +
		`<m:den><m:r><m:t>b</m:t></m:r></m:den></m:f></m:oMath></m:oMathPara></w:p>`
	b := build(t, body, nil)
	formulas := role(b.root, "Formula")
	if len(formulas) != 2 {
		t.Fatalf("%d formulas", len(formulas))
	}
	inline := formulas[0]
	if inline.Kind != layout.Replaced || inline.Picture == nil || !inline.Picture.HasBaseline || inline.Alt != "𝑥 = 1" {
		t.Fatalf("inline formula %+v", inline)
	}
	if inline.Style.FontSize != 14 {
		t.Errorf("inline formula at %g points, want its run's 14", inline.Style.FontSize)
	}
	if b.d.formulas == nil {
		t.Fatal("no setter")
	}
	block := find(b.root, func(n *layout.Node) bool {
		return n.Kind == layout.Element && n.Style.Display == css.Block && len(n.Children) == 1 && n.Children[0] == formulas[1]
	})
	if len(block) != 1 || block[0].Style.TextAlign != css.AlignLeft {
		t.Fatalf("display formula not in a left-aligned block: %d", len(block))
	}
	if formulas[1].Alt != "𝑎 𝑏" {
		t.Errorf("alt text %q", formulas[1].Alt)
	}
}

// TestMath_EquationField draws an EQ field (17.16.5.20) as a formula in
// the run's own font in place of its result, which Word does not store.
func TestMath_EquationField(t *testing.T) {
	t.Parallel()
	body := `<w:p><w:r><w:rPr><w:rFonts w:ascii="Test Sans" w:hAnsi="Test Sans"/></w:rPr><w:fldChar w:fldCharType="begin"/></w:r>` +
		`<w:r><w:instrText xml:space="preserve"> EQ \a \al (Milk,Eggs) </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` +
		`<w:r><w:t>cached</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	b := build(t, body, nil)
	formulas := role(b.root, "Formula")
	if len(formulas) != 1 || formulas[0].Alt != "Milk Eggs" || formulas[0].Picture == nil {
		t.Fatalf("formulas %+v", formulas)
	}
	if got := textOf(b.root); got != "" {
		t.Errorf("text %q: the cached result shows", got)
	}
}

// TestMath_WhereParagraphsAndRunsStand reads an equation wherever the schema
// puts one: in the body in place of a paragraph, inserted there or in a
// paragraph, and in what a math paragraph wraps its equations in.
func TestMath_WhereParagraphsAndRunsStand(t *testing.T) {
	t.Parallel()
	const (
		zone = `<m:oMath><m:r><m:t>x=1</m:t></m:r></m:oMath>`
		para = `<m:oMathPara>` + zone + `</m:oMathPara>`
		ins  = `<w:ins w:id="1" w:author="A">`
	)
	for name, body := range map[string]string{
		"inserted in a paragraph":      `<w:p>` + ins + zone + `</w:ins></w:p>`,
		"in the body":                  para,
		"inserted in the body":         ins + zone + `</w:ins>`,
		"math paragraph inserted":      ins + para + `</w:ins>`,
		"moved to":                     `<w:moveTo w:id="1" w:author="A">` + para + `</w:moveTo>`,
		"in a cell":                    `<w:tbl><w:tr><w:tc>` + ins + para + `</w:ins><w:p/></w:tc></w:tr></w:tbl>`,
		"in a content control":         `<w:sdt><w:sdtContent>` + para + `</w:sdtContent></w:sdt>`,
		"inserted in the paragraph":    `<w:p><m:oMathPara>` + ins + zone + `</w:ins></m:oMathPara></w:p>`,
		"smart tag in the paragraph":   `<w:p><m:oMathPara><w:smartTag>` + zone + `</w:smartTag></m:oMathPara></w:p>`,
		"control within the paragraph": `<w:p><m:oMathPara><w:sdt><w:sdtContent>` + zone + `</w:sdtContent></w:sdt></m:oMathPara></w:p>`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			formulas := role(build(t, body+`<w:p/>`, nil).root, "Formula")
			if len(formulas) != 1 || formulas[0].Alt != "𝑥 = 1" {
				t.Errorf("formulas %+v, want x = 1", formulas)
			}
		})
	}
}
