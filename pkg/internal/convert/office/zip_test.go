package office

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"testing/iotest"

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
		data, err := ReadEntry(t.Context(), mem, bytes.NewReader(make([]byte, tc.size)), "a.bin", uint64(tc.compressed), 0)
		if errors.Is(err, limits.ErrMemoryBudget) != tc.refused || !tc.refused && (err != nil || len(data) != tc.size) {
			t.Errorf("%s: %d bytes, %v", name, len(data), err)
		}
		if got := limits.Field(context.Cause(ctx)); (got == "MaxConvertMemoryBytes") != tc.refused {
			t.Errorf("%s: the conversion ends with the field %q", name, got)
		}
	}
}

// TestEntryRoom pins how far an entry may inflate: to the memory budget,
// and to 256 MiB without one.
func TestEntryRoom(t *testing.T) {
	t.Parallel()
	_, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 700 << 20})
	defer done()
	if got, bare := EntryRoom(mem), EntryRoom(nil); got != 700<<20 || bare != 256<<20 {
		t.Errorf("room %d, without a budget %d", got, bare)
	}
}

// stopsAfter is a context that ends once its error was asked for n times.
type stopsAfter struct {
	context.Context //nolint:containedctx // it is the context
	n               int
}

func (s *stopsAfter) Err() error {
	if s.n--; s.n < 0 {
		return context.Canceled
	}
	return nil
}

// TestHoldEntry pins that the bytes of an entry are charged as they are read,
// whatever its header declares, and that reading one sees its context end.
func TestHoldEntry(t *testing.T) {
	t.Parallel()
	const size = 3 << 20
	for _, declared := range []uint64{0, 10, size, size + 5, 1 << 62} {
		_, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
		defer done()
		data, held, err := HoldEntry(t.Context(), mem, iotest.DataErrReader(iotest.HalfReader(bytes.NewReader(make([]byte, size)))), "a.xml", 4000, declared)
		if err != nil || len(data) != size || held < size || held != mem.Held() || held > 2*size {
			t.Errorf("declared %d: %d bytes, %d held of %d charged, %v", declared, len(data), held, mem.Held(), err)
		}
		if _, _, err := HoldEntry(&stopsAfter{t.Context(), 5}, mem, bytes.NewReader(make([]byte, 1<<20)), "a.xml", 1000, 0); !errors.Is(err, context.Canceled) || mem.Held() != held {
			t.Errorf("a context that ends: %v, %d bytes charged", err, mem.Held()-held)
		}
	}
}
