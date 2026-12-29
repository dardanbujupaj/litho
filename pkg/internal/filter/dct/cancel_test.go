package dct

import (
	"context"
	"errors"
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

// TestDecode_CancelInsideThePixels cancels once the scan is decoded: the
// samples are reconstructed after it, a row of MCUs at a time.
func TestDecode_CancelInsideThePixels(t *testing.T) {
	t.Parallel()

	data, err := Encode(context.Background(), make([]byte, 16*160), 16, 160, 1, EncodeOptions{Quality: 50})
	if err != nil {
		t.Fatal(err)
	}
	// 40 blocks: the scan asks for no check, the 20 rows of MCUs for one each.
	if _, _, _, _, err := Decode(&countedContext{Context: context.Background(), n: 10}, data, -1, 0, DefaultMaxSamples); !errors.Is(err, context.Canceled) {
		t.Errorf("Decode: %v, want the context's error", err)
	}
	if _, _, _, _, err := Decode(&countedContext{Context: context.Background(), n: 20}, data, -1, 0, DefaultMaxSamples); err != nil {
		t.Errorf("Decode: %v", err)
	}
}

// TestOptimizeHuffman_CancelBetweenSegments cancels the walk of a JPEG whose
// scan is too short to ask for a check of its own.
func TestOptimizeHuffman_CancelBetweenSegments(t *testing.T) {
	t.Parallel()

	data, err := Encode(context.Background(), make([]byte, 64), 8, 8, 1, EncodeOptions{Quality: 50})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := OptimizeHuffman(&countedContext{Context: context.Background(), n: 2}, data); !errors.Is(err, context.Canceled) {
		t.Errorf("OptimizeHuffman: %v, want the context's error", err)
	}
}
