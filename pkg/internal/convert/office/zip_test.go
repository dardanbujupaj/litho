package office

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestReadEntry pins what an entry read whole may inflate to: what the memory
// budget has left, or its own compressed bytes when they are more.
func TestReadEntry(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		size, compressed int
		held             int64
		refused          bool
	}{
		"any ratio the budget holds":   {size: 1000, compressed: 1},
		"past the budget":              {size: 1001, compressed: 1, refused: true},
		"past what the budget has":     {size: 600, compressed: 1, held: 500, refused: true},
		"no larger than it was stored": {size: 2000, compressed: 2000, held: 500},
	} {
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1000})
		defer done()
		if err := mem.Charge(tc.held, "boxes"); err != nil {
			t.Fatal(err)
		}
		data, err := ReadEntry(mem, bytes.NewReader(make([]byte, tc.size)), "a.bin", uint64(tc.compressed))
		if errors.Is(err, limits.ErrMemoryBudget) != tc.refused || !tc.refused && (err != nil || len(data) != tc.size) {
			t.Errorf("%s: %d bytes, %v", name, len(data), err)
		}
		if got := limits.Field(context.Cause(ctx)); (got == "MaxConvertMemoryBytes") != tc.refused {
			t.Errorf("%s: the conversion ends with the field %q", name, got)
		}
	}
}
