package recolor

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/shade"
)

// TestBitWriterReadsBack writes fields of every width a mesh holds, each group on
// a byte boundary, and reads them back as the renderer reads mesh data.
func TestBitWriterReadsBack(t *testing.T) {
	t.Parallel()
	widths := []int{1, 2, 4, 8, 12, 16, 24, 32}
	value := func(i, n int) uint64 { return (0xA5C3F00F + uint64(i)) & (1<<uint(n) - 1) }
	var w bitWriter
	for i := range widths {
		for j, n := range widths[i:] {
			w.write(value(j, n), n)
		}
		w.align()
	}
	r := shade.NewBitReader(w.data)
	for i := range widths {
		for j, n := range widths[i:] {
			if got, ok := r.Read(n); !ok || got != value(j, n) {
				t.Fatalf("group %d, %d bits: %x, %v, want %x", i, n, got, ok, value(j, n))
			}
		}
		r.Align()
	}
	if _, ok := r.Read(1); ok {
		t.Error("bits past those written")
	}
}
