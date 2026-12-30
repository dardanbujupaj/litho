package content

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestInlineDataLengthSaturates pins that a length written as a real past the
// range of int reads the same on every platform: past the end of any stream
// when it is positive, and before its start when it is negative.
func TestInlineDataLengthSaturates(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		value ast.PdfReal
		want  int64
	}{{1e30, math.MaxInt}, {-1e30, math.MinInt}, {12.9, 12}, {-3.5, -3}} {
		got := inlineDataLength(ast.PdfDict{"L": tc.value})
		if !got.set || got.n != tc.want {
			t.Errorf("/L %v reads as %d, want %d", tc.value, got.n, tc.want)
		}
	}
}
