package jbig2

import (
	"context"
	"encoding/binary"
	"testing"
)

// countedContext is done once Err has been asked n times, so a test tells how
// often a loop checks its context without waiting for a deadline.
type countedContext struct {
	context.Context
	n int
}

func (c *countedContext) Err() error {
	if c.n--; c.n < 0 {
		return context.Canceled
	}
	return nil
}

// TestDecode_NoWidthIsNotWalked decodes regions of no width and the tallest
// height a header states. They hold no pixel and cost the budget nothing, so
// nothing may walk their rows: a walk asks the context far more often than
// this one allows.
func TestDecode_NoWidthIsNotWalked(t *testing.T) {
	t.Parallel()

	const tallest = 1<<31 - 1
	ctx := &countedContext{Context: context.Background(), n: 100}
	page := make([]byte, 19)
	binary.BigEndian.PutUint32(page, 8)
	binary.BigEndian.PutUint32(page[4:], 8)
	info := make([]byte, regionInfoSize)
	binary.BigEndian.PutUint32(info[4:], tallest)
	stream := concat(
		segmentBytes(0, typePageInformation, 1, page),
		segmentBytes(1, typeImmediateGeneric, 1, concat(info, []byte{2 << 1, 2, 0xFF})),
		segmentBytes(2, typeImmediateRefinement, 1, concat(info, []byte{1})),
	)
	bm, err := Decode(ctx, stream, nil, DefaultMaxBitmapBytes)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if bm.Width != 8 || bm.Height != 8 {
		t.Errorf("page of %dx%d, want 8x8", bm.Width, bm.Height)
	}

	// Many cuts of no width out of one tall bitmap, as a height class of a
	// Huffman-coded dictionary asks for.
	tall := &Bitmap{Height: tallest}
	for range 1000 {
		cut, err := tall.columns(0, 0)
		if err != nil || cut.Width != 0 || cut.Height != tallest {
			t.Fatalf("columns: %v, %v", cut, err)
		}
	}
}
