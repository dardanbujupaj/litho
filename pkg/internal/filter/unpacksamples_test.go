package filter

import (
	"fmt"
	"testing"
)

// TestUnpackSamples_ReadsAsBitSample pins that a row unpacked at once holds
// what [BitSample] reads one sample at a time, for every depth, row length
// and scale the callers use.
func TestUnpackSamples_ReadsAsBitSample(t *testing.T) {
	t.Parallel()

	row := make([]byte, 40)
	for i := range row {
		row[i] = byte(i*73 + 41)
	}
	for _, bpc := range []int{1, 2, 4} {
		mask := byte(1<<bpc - 1)
		for _, scale := range []byte{1, 255 / mask} {
			for n := range len(row)*8/bpc + 1 {
				dst := make([]byte, n)
				UnpackSamples(dst, row[:(n*bpc+7)/8], bpc, scale)
				for i, got := range dst {
					if want := BitSample(row, i, bpc, mask) * scale; got != want {
						t.Fatalf("%d bits, %d samples, scale %d: sample %d = %d, want %d", bpc, n, scale, i, got, want)
					}
				}
			}
		}
	}
}

func BenchmarkUnpackSamples(b *testing.B) {
	row := make([]byte, 310)
	for i := range row {
		row[i] = byte(i * 73)
	}
	for _, bpc := range []int{1, 2, 4} {
		dst := make([]byte, len(row)*8/bpc-1)
		b.Run(fmt.Sprintf("%d/row", bpc), func(b *testing.B) {
			for b.Loop() {
				UnpackSamples(dst, row, bpc, 255/byte(1<<bpc-1))
			}
		})
		b.Run(fmt.Sprintf("%d/sample", bpc), func(b *testing.B) {
			for b.Loop() {
				for i := range dst {
					dst[i] = BitSample(row, i, bpc, byte(1<<bpc-1)) * (255 / byte(1<<bpc-1))
				}
			}
		})
	}
}
