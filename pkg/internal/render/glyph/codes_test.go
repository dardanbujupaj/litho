package glyph

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// TestCodesOfAShortStringDoNotAllocate guards the inlining [Font.Codes] rests
// on: a page shows one short string per piece of a TJ array.
func TestCodesOfAShortStringDoNotAllocate(t *testing.T) {
	program := fontbuild.TrueType{PostScriptName: "T", Family: "T", Subfamily: "Regular", Glyphs: glyphs}.Build()
	f := load(t, cidTrueType(program, ast.PdfName("Identity")), Options{})
	data := make([]byte, 2*stackCodes)
	n := 0
	if allocs := testing.AllocsPerRun(100, func() {
		for _, code := range f.Codes(data) {
			n += len(code.Bytes)
		}
	}); allocs != 0 {
		t.Errorf("splitting %d bytes made %v allocations, want none", len(data), allocs)
	}
	if n == 0 {
		t.Error("the string split into no code")
	}
}
