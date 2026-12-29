package ioat

import (
	"bytes"
	"io"
	"math"
	"testing"
)

// TestNegativeOffsetFails asserts that a Reader positioned at a negative
// offset, such as one a damaged /Prev gives, fails its reads with the error of
// the underlying reader, at the lowest offset as at -1: the distance from there
// to the limit passes the int64 range.
func TestNegativeOffsetFails(t *testing.T) {
	data := []byte("1 0 obj null endobj")
	for _, offset := range []int64{-1, math.MinInt64} {
		for _, limit := range []int64{-1, 7} {
			r := NewReader(bytes.NewReader(data), int64(len(data)), offset)
			r.SetLimit(limit)
			if c, err := r.ReadByte(); err == nil || err == io.EOF {
				t.Errorf("offset %d, limit %d: ReadByte = %d, %v; want the underlying reader's error", offset, limit, c, err)
			}
			if got := r.Position(); got != offset {
				t.Errorf("offset %d, limit %d: Position = %d after a failed read, want it unchanged", offset, limit, got)
			}
		}
	}
}
