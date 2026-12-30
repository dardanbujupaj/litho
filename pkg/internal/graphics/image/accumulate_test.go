package image

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/filter"
)

// TestAccumulateRows_SumEverySampleOfItsBox pins that the row sums of the
// reduced readings, which count bits and unpack rows by the byte, hold what
// adding one sample at a time gives, for every depth, box and row end.
func TestAccumulateRows_SumEverySampleOfItsBox(t *testing.T) {
	t.Parallel()

	row := make([]byte, 160)
	for i := range row {
		row[i] = byte(i*89 + i/3)
	}
	var lut [256]byte
	for i := range lut {
		lut[i] = byte(255 - i/2)
	}
	sample := func(i, bpc int) byte {
		switch bpc {
		case 8:
			return row[i]
		case 16:
			return row[2*i]
		}
		top := byte(1<<bpc - 1)
		return filter.BitSample(row, i, bpc, top) * (255 / top)
	}
	for _, bpc := range []int{1, 2, 4, 8, 16} {
		for _, n := range []int{1, 3} {
			for _, width := range []int{1, 7, 8, 9, 20, 26} {
				for _, kx := range []int{1, 2, 3, 7, 8, 9, 16, 26} {
					kx = min(kx, width)
					packed := row[:(width*n*bpc+7)/8]
					want := make([]uint64, ceilDiv(width, kx)*n)
					for i := range width * n {
						want[i/n/kx*n+i%n] += uint64(sample(i, bpc))
					}
					got := make([]uint64, len(want))
					accumulateImageRow(got, packed, width, n, bpc, kx)
					if !slices.Equal(got, want) {
						t.Fatalf("%d bits, %d components, %d pixels in boxes of %d: %v, want %v", bpc, n, width, kx, got, want)
					}
					clear(got)
					values, depth := unpackRow(unpackBuffer(int64(width*n), bpc), packed, bpc)
					accumulateImageRow(got, values, width, n, depth, kx)
					if !slices.Equal(got, want) {
						t.Fatalf("%d bits unpacked, %d components, %d pixels in boxes of %d: %v, want %v", bpc, n, width, kx, got, want)
					}
					if n > 1 {
						continue
					}
					clear(want)
					for i := range width {
						want[i/kx] += uint64(lut[sample(i, bpc)])
					}
					clear(got)
					accumulateMaskRow(got, packed, width, bpc, kx, &lut)
					if !slices.Equal(got, want) {
						t.Fatalf("mask of %d bits, %d pixels in boxes of %d: %v, want %v", bpc, width, kx, got, want)
					}
				}
			}
		}
	}
}
