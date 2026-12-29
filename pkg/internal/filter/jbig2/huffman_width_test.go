package jbig2

import (
	"errors"
	"testing"
)

// TestHuffTable_LongestCodes reads codes and offsets of 32 bits whose top bit
// is set, which an int of 32 bits holds as negative.
func TestHuffTable_LongestCodes(t *testing.T) {
	t.Parallel()

	// One code of each length from 1 to 32 and a second of 32: a complete
	// code whose last one is 32 bits set.
	lines := make([]huffLine, 0, maxPrefixLen+1)
	for n := 1; n <= maxPrefixLen; n++ {
		lines = append(lines, huffLine{prefLen: n, rangeLow: int64(n)})
	}
	lines = append(lines, huffLine{prefLen: maxPrefixLen, rangeLen: 32, rangeLow: 1000})
	table, err := newHuffTable(lines)
	if err != nil {
		t.Fatalf("newHuffTable: %v", err)
	}
	r := &bitReader{data: []byte{0xFF, 0xFF, 0xFF, 0xFE, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}}
	for _, want := range []int64{32, 1000 + 0xFFFFFFFF} {
		if got, err := table.value(r, "value"); err != nil || got != want {
			t.Errorf("decoded %d (%v), want %d", got, err, want)
		}
	}

	// One more code of 32 bits has no room left.
	if _, err := newHuffTable(append(lines, huffLine{prefLen: maxPrefixLen})); !errors.Is(err, ErrMalformed) {
		t.Errorf("an oversubscribed table: %v, want ErrMalformed", err)
	}
}
