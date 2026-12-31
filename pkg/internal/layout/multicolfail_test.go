package layout

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// endsAt is a context that ends when it is asked for the at-th time.
type endsAt struct {
	context.Context
	asked, at int
}

func (c *endsAt) Err() error {
	if c.asked++; c.at > 0 && c.asked >= c.at {
		return context.Canceled
	}
	return nil
}

// TestMulticol_BalancingStopsWithTheContext ends the context in one layout or
// another of the several that balancing the last row of columns takes: each
// returns the context's error.
func TestMulticol_BalancingStopsWithTheContext(t *testing.T) {
	t.Parallel()
	fonts := ahem(t)
	kids := make([]*Node, 0, 1500)
	for range cap(kids) {
		kids = append(kids, el(sty(height(1))))
	}
	root := doc(el(sty(columns(2, 0), func(s *css.Style) { s.Columns.Fill = css.FillBalance }), kids...))
	layout := func(at int) (int, error) {
		ctx := &endsAt{Context: t.Context(), at: at}
		_, err := Layout(ctx, root, fonts, Options{Page: page(100, 100)})
		return ctx.asked, err
	}
	asked, err := layout(0)
	if err != nil {
		t.Fatal(err)
	}
	for at := 1; at <= asked; at++ {
		if _, err := layout(at); !errors.Is(err, context.Canceled) {
			t.Errorf("ended at the check %d of %d: %v", at, asked, err)
		}
	}
}
