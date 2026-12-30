package office

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestHold_RefusesWithAFullBudget checks that data of an unknown size read
// with nothing left of the budget is refused, and not read for ever.
func TestHold_RefusesWithAFullBudget(t *testing.T) {
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	if err := mem.Charge(EntryRoom(mem), "the rest"); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	_, _, err := Hold(ctx, mem, bytes.NewReader([]byte("some data")), "a resource", 0, 0)
	if limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("error %v, want the budget's refusal", err)
	}
}
