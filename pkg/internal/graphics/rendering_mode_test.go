package graphics

import (
	"context"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// TestRenderingModeSaturates pins that a text rendering mode past the range
// of int reads the same on every platform.
func TestRenderingModeSaturates(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		operand ast.PdfObject
		want    int
	}{{ast.PdfReal(1e30), math.MaxInt}, {ast.PdfReal(-1e30), math.MinInt}, {ast.PdfReal(2.9), 2}, {ast.PdfInt(7), 7}} {
		m := NewMachine([4]float64{0, 0, 612, 792})
		if err := m.ExecuteOne(context.Background(), content.Operation{Operator: "Tr", Operands: []ast.PdfObject{tc.operand}}); err != nil {
			t.Fatal(err)
		}
		if got := m.Current().Text.Tmode; got != tc.want {
			t.Errorf("%v Tr sets the mode %d, want %d", tc.operand, got, tc.want)
		}
	}
}
