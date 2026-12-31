package typeset

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// linksTo returns n links, to addresses of their own or, with inside, to
// points of the first page.
func linksTo(n int, inside bool) []Link {
	links := make([]Link, n)
	for i := range links {
		links[i].Rect = Rect{X: 1.5, Y: float64(i) + 0.25, Width: 10, Height: 10}
		if inside {
			links[i].Dest = &Dest{Page: 1, Y: float64(i) + 0.5}
		} else {
			links[i].URI = fmt.Sprintf("https://example.com/%d", i)
		}
	}
	return links
}

// TestLinkCostCoversALink holds what the writer charges for a link to what it
// holds until the file is written.
func TestLinkCostCoversALink(t *testing.T) {
	for _, inside := range []bool{false, true} {
		const n = 20_000
		ctx, mem, cancel := limits.WithBudget(context.Background(), models.Limits{})
		w := newDocWriter(ctx, Options{Spool: -1}, Version17, false)
		links := linksTo(n, inside)
		before := liveHeap()
		if err := w.page(ctx, &Page{Width: 600, Height: 600}, links); err != nil {
			t.Fatal(err)
		}
		if _, err := w.finish(ctx, &Document{}, "", func(d Dest) Dest { return d }); err != nil {
			t.Fatal(err)
		}
		held := liveHeap() - before
		if charged := mem.Held(); held > charged {
			t.Errorf("to a page %v: the writer holds %d bytes a link, past the %d charged", inside, held/n, charged/n)
		}
		runtime.KeepAlive(w)
		runtime.KeepAlive(links)
		cancel()
	}
}

// TestLinks_StopAtTheBudgetAndTheContext checks the links of a document stop
// at the memory budget, with the field to raise, and their annotations when
// the context ends.
func TestLinks_StopAtTheBudgetAndTheContext(t *testing.T) {
	t.Parallel()
	page := &Page{Width: 600, Height: 600}
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	w := newDocWriter(ctx, Options{Spool: -1}, Version17, false)
	err := w.page(ctx, page, linksTo(8192, false))
	if !errors.Is(err, limits.ErrMemoryBudget) || limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("%v, naming %q, want the budget's refusal", err, limits.Field(err))
	}

	w = newDocWriter(t.Context(), Options{Spool: -1}, Version17, false)
	if err := w.page(t.Context(), page, linksTo(2, false)); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := w.finish(ended, &Document{}, "", func(d Dest) Dest { return d }); !errors.Is(err, context.Canceled) {
		t.Errorf("finish = %v, want the context's error", err)
	}
}
