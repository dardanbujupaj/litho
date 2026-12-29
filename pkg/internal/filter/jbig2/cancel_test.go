package jbig2

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/filter/mq"
)

// TestDecode_CancelInsideAWideRow cancels while one row decodes: the caps bound
// an area, so a region of one row may hold every pixel they admit.
func TestDecode_CancelInsideAWideRow(t *testing.T) {
	t.Parallel()

	const width = 8 * pixelsPerCancelCheck
	at := [][2]int{{2, -1}}
	stream := genericStream(width, 1, 2, false, at, nil)
	if _, err := Decode(&countedContext{Context: context.Background(), n: 6}, stream, nil, DefaultMaxBitmapBytes); !errors.Is(err, context.Canceled) {
		t.Errorf("generic region: %v, want the context's error", err)
	}

	ref, err := newBitmap(width, 1)
	if err != nil {
		t.Fatal(err)
	}
	st := &arithState{dec: mq.NewDecoder(nil), gr: make([]mq.Context, refineContexts(1)), budget: &budget{}}
	p := refineParams{width: width, height: 1, template: 1, reference: ref}
	if _, err := decodeRefinement(&countedContext{Context: context.Background(), n: 4}, p, st); !errors.Is(err, context.Canceled) {
		t.Errorf("refinement: %v, want the context's error", err)
	}
}

// TestDecode_CancelInsideAStrip cancels inside a text region's one strip, which
// may hold every instance the region has.
func TestDecode_CancelInsideAStrip(t *testing.T) {
	t.Parallel()

	symbol, err := newBitmap(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	p := textParams{width: 8, height: 8, numInstances: 1000, strips: 1, syms: []*Bitmap{symbol}}
	src := &oneStrip{}
	if _, err := decodeText(&countedContext{Context: context.Background(), n: 100}, p, src); !errors.Is(err, context.Canceled) {
		t.Errorf("decodeText: %v, want the context's error", err)
	}
	if src.read > 200 {
		t.Errorf("decodeText read %d instances after the context was done", src.read)
	}
}

// oneStrip is a text region whose first strip never ends.
type oneStrip struct {
	textSource
	read int
}

func (*oneStrip) deltaT() (int64, error)          { return 0, nil }
func (*oneStrip) firstS() (int64, error)          { return 0, nil }
func (*oneStrip) symbolID() (int64, error)        { return 0, nil }
func (*oneStrip) chargeBuffer(int64, int64) error { return nil }
func (s *oneStrip) deltaS() (int64, bool, error) {
	s.read++
	return 0, true, nil
}
