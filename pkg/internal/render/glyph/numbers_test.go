package glyph

import (
	"context"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestFontFlagsPastTheIntegerRange reads /Flags no integer type holds as no
// flag, on every platform, and one past 32 bits by its low bits.
func TestFontFlagsPastTheIntegerRange(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		flags    ast.PdfObject
		symbolic bool
	}{
		{ast.PdfInt(4), true},
		{ast.PdfReal(4), true},
		{ast.PdfInt(1<<32 + 4), true},
		{ast.PdfInt(1 << 32), false},
		{ast.PdfReal(1e19), false},
		{ast.PdfReal(math.Inf(1)), false},
		{ast.PdfReal(-1e19), false},
		{ast.PdfReal(math.NaN()), false},
		{nil, false},
	} {
		if got := fontFlags(t.Context(), nil, ast.PdfDict{"Flags": tt.flags})&flagSymbolic != 0; got != tt.symbolic {
			t.Errorf("/Flags %v is symbolic: %v, want %v", tt.flags, got, tt.symbolic)
		}
	}
}

// TestFontFlagsWrittenAsAReference reads the flags a descriptor names in
// another object (ISO 32000-1, 7.3.10).
func TestFontFlagsWrittenAsAReference(t *testing.T) {
	t.Parallel()
	doc := fileOf(t, []string{"4"})
	if got := fontFlags(t.Context(), doc, ast.PdfDict{"Flags": ast.PdfIndirectRef{ObjectNum: 1}}); got&flagSymbolic == 0 {
		t.Errorf("flags %d, want the font symbolic", got)
	}
}

// TestDifferencesPastTheCodes names nothing from a run that starts past the
// 256 codes or before them, and goes on with the next run.
func TestDifferencesPastTheCodes(t *testing.T) {
	t.Parallel()
	for _, start := range []ast.PdfObject{
		ast.PdfInt(256), ast.PdfInt(math.MaxInt64), ast.PdfInt(-1), ast.PdfInt(math.MinInt64),
		ast.PdfReal(1e300), ast.PdfReal(-1e300), ast.PdfReal(math.NaN()),
	} {
		var names nameTable
		applyDifferences(context.Background(), testDoc(), &names, ast.PdfArray{start, ast.PdfName("A"), ast.PdfName("B"), ast.PdfReal(65), ast.PdfName("C")})
		want := nameTable{65: "C"}
		if names != want {
			t.Errorf("a run at %v named %q", start, names)
		}
	}
}
