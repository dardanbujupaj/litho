package epub

import (
	"bytes"
	"strings"
	"testing"
)

func TestConvert_FencesOfFormulas(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"defaults", `<mfenced><mi>x</mi><mi>y</mi></mfenced>`, "(x,y)"},
		{"fences", `<mfenced open=" [ " close="]"><mi>x</mi></mfenced>`, "[x]"},
		{"no fence", `<mfenced open="" close="|"><mi>x</mi></mfenced>`, "x|"},
		{"no separator", `<mfenced separators=""><mi>x</mi><mi>y</mi></mfenced>`, "(xy)"},
		{"separators run out", `<mfenced separators="; ,"><mi>x</mi><mi>y</mi><mi>z</mi><mi>w</mi></mfenced>`, "(x;y,z,w)"},
		{"nested", `<mfenced><mi>x</mi><mfenced open="{" close="}"><mi>y</mi></mfenced></mfenced>`, "(x,{y})"},
		{"empty", `<mfenced/>`, "()"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc, _, err := parseContent(t.Context(), []byte(xhtml("", `<math xmlns="http://www.w3.org/1998/Math/MathML">`+tt.in+`</math>`)))
			if err != nil {
				t.Fatal(err)
			}
			expandFences(doc)
			if got := strings.ReplaceAll(textOf(descendants(doc, "math")[0]), " ", ""); got != tt.want {
				t.Errorf("formula = %q, want %q", got, tt.want)
			}
		})
	}

	// The converter runs it.
	doc := convert(t, chapters("", "", []string{xhtml("", `<p><math xmlns="http://www.w3.org/1998/Math/MathML"><mfenced open="[" close="]"><mn>1</mn></mfenced></math></p>`)}), Options{})
	if got := strings.ReplaceAll(pageText(doc.Pages[0]), " ", ""); got != "[1]" {
		t.Errorf("page = %q, want [1]", got)
	}
}

func TestConvert_FormulasTakeAMathFont(t *testing.T) {
	face := testFace("Any Face")
	head := `<style>@font-face { font-family: "STIX Two Math"; src: url(m.ttf) }</style>`
	formula := `<p>a</p><p><math xmlns="http://www.w3.org/1998/Math/MathML"><mn>1</mn></math></p>`
	doc := convert(t, chapters("", item("m.ttf"), []string{xhtml(head, formula)}, file{"OPS/m.ttf", string(face)}), Options{})
	runs := textRuns(doc.Pages[0])
	if len(runs) != 2 || bytes.Equal(runs[0].Face.Program, face) || !bytes.Equal(runs[1].Face.Program, face) {
		t.Errorf("the formula, and it alone, is not in the mathematical font: %d runs, %v", len(runs), doc.Warnings)
	}
}
