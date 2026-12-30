package blend

import (
	"context"
	"image"
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics/function"
)

// TestMaskValuesAreNumbers derives masks from what a hostile function gives:
// 0 to a negative power, times a zero spread, is NaN. A mask reads it as 0,
// inside the group and outside it, and never indexes its transfer table with
// it, which Go converts to the most negative int on amd64.
func TestMaskValuesAreNumbers(t *testing.T) {
	ctx := context.Background()
	one := ast.PdfArray{ast.PdfInt(1)}
	nanAtZero := exponential(t, one, one, -1)
	if out, err := nanAtZero.Eval([]float64{0}); err != nil || !math.IsNaN(out[0]) {
		t.Fatalf("the function gives %v, %v at 0, want NaN", out, err)
	}
	invert := exponential(t, one, ast.PdfArray{ast.PdfInt(0)}, 1)
	nan := float32(math.NaN())

	page := func(c Components) *Group {
		g, err := NewGroup(image.Rect(0, 0, 3, 1), Backdrop{}, Attributes{Isolated: true}, testBudget)
		if err != nil {
			t.Fatal(err)
		}
		g.Paint(1, 0, Normal, c, 1, 1)
		return g
	}
	for _, tc := range []struct {
		name string
		g    *Group
		tr   *function.Function
		x    int
		want float32
	}{
		{"a transfer function that is NaN at the outside value", page(Components{1, 1, 1}), nanAtZero, 9, 0},
		{"a transfer function that is NaN at a pixel's value", page(Components{}), nanAtZero, 1, 0},
		{"a NaN colour", page(Components{nan, nan, nan}), nil, 1, 0},
		{"a NaN colour through a transfer function", page(Components{nan, nan, nan}), invert, 1, 1},
	} {
		m, err := LuminosityMask(ctx, tc.g, Components{}, tc.tr, testBudget)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := m.At(tc.x, 0); got != tc.want {
			t.Errorf("%s: the mask is %g, want %g", tc.name, got, tc.want)
		}
	}
}

// TestSpotInkOfNaN reads a spot table at an ink that is no number, which
// prints none.
func TestSpotInkOfNaN(t *testing.T) {
	gold := SpotTable{{0, 0, 0, 0}, {0, 0.2, 1, 0}, {0, 0.4, 1, 0}}
	if got := gold.at(float32(math.NaN())); got != (Components{}) {
		t.Errorf("the process inks are %v, want none", got)
	}
}
