package writer

import (
	"context"
	"fmt"
)

// maxResamplePixels is the most pixels a source [resampleRows] takes may hold,
// so that a sum of 255 x w x h fits 64 bits. It is an overflow guard, not
// spec-mandated; no source within the default stream budget reaches it.
const maxResamplePixels = 1 << 31

// resampleArea averages samples, rows of w x h pixels of c components at 8
// bits each, down to w2 x h2 pixels. Each target pixel is the mean of the
// source area it covers, every source pixel weighted by the exact share of
// it the target pixel covers, so a target pixel that covers a source pixel
// in part takes that part of it. This is the average of Ghostscript's
// /Average downsampling generalised to a factor that is not whole, and it
// works on each component of the image's own colour space as it stands
// (ISO 32000-1, 8.9.5: the samples are values in that space, and a mean of
// them is one).
//
// The arithmetic is integer: in units of 1/w2 of a source pixel across and
// 1/h2 down, a target pixel covers w by h units and a source pixel w2 by h2,
// so every weight is a whole number, the weights of one target pixel sum to
// w x h, and the mean is rounded half up. The result is the same on every
// machine. Rows are read and written in order, one source row and one row
// of sums at a time beside the output.
//
// w x h must be at most [maxResamplePixels].
func resampleArea(ctx context.Context, samples []byte, w, h, c, w2, h2 int) ([]byte, error) {
	if w < 1 || h < 1 || c < 1 || w2 < 1 || h2 < 1 || w2 > w || h2 > h ||
		int64(w)*int64(h) > maxResamplePixels || int64(len(samples)) < int64(w)*int64(h)*int64(c) {
		return nil, fmt.Errorf("%w: %dx%d of %d components to %dx%d from %d bytes", errResampleInput, w, h, c, w2, h2, len(samples))
	}
	rowBytes := w * c // fits int: at most len(samples), checked above
	i := 0
	return resampleRows(ctx, w, h, c, w2, h2, func() ([]byte, error) {
		row := samples[i*rowBytes : (i+1)*rowBytes] // fits int: i < h and h*w*c <= len(samples), checked in int64 above
		i++
		return row, nil
	})
}

// resampleRows is [resampleArea] over rows that next returns in order, h
// of them, each w x c samples long; an error of next ends it. It holds one
// row of sums and the output, never the source.
func resampleRows(ctx context.Context, w, h, c, w2, h2 int, next func() ([]byte, error)) ([]byte, error) {
	if w < 1 || h < 1 || c < 1 || w2 < 1 || h2 < 1 || w2 > w || h2 > h || int64(w)*int64(h) > maxResamplePixels {
		return nil, fmt.Errorf("%w: %dx%d of %d components to %dx%d", errResampleInput, w, h, c, w2, h2)
	}
	out := make([]byte, 0, w2*h2*c) // fits int: w2*h2*c <= w*h*c <= MaxStreamBytes, checked by planReduction
	hsum := make([]uint64, w2*c)    // fits int: w2*c <= w*c <= w*h*c <= MaxStreamBytes, checked by planReduction
	acc := make([]uint64, w2*c)     // fits int: w2*c <= w*c <= w*h*c <= MaxStreamBytes, checked by planReduction
	total := uint64(w) * uint64(h)  //nolint:gosec // Both positive, checked above.
	half := total / 2

	// Down the image, in units of 1/h2 of a source row: target row y covers
	// [y*h, (y+1)*h), source row i covers [i*h2, (i+1)*h2).
	y := int64(0)
	for i := range h {
		if i%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, fmt.Errorf("resampling: %w", err)
			}
		}
		row, err := next()
		if err != nil {
			return nil, fmt.Errorf("resampling row %d: %w", i, err)
		}
		resampleRow(row, w, c, w2, hsum)
		lo, hi := int64(i)*int64(h2), int64(i+1)*int64(h2)
		for lo < hi {
			bound := (y + 1) * int64(h)
			seg := min(hi, bound) - lo
			weight := uint64(seg) //nolint:gosec // Positive: lo < hi and lo < bound.
			for k, v := range hsum {
				acc[k] += v * weight
			}
			lo += seg
			if lo == bound {
				for _, v := range acc {
					out = append(out, byte((v+half)/total)) //nolint:gosec // A weighted mean of bytes, at most 255.
				}
				clear(acc)
				y++
			}
		}
	}
	return out, nil
}

// resampleRow writes into sums the weighted sums of one source row of w
// pixels of c components across w2 target pixels: in units of 1/w2 of a
// source pixel, target pixel x covers [x*w, (x+1)*w) and source pixel j
// covers [j*w2, (j+1)*w2), and each sum takes each source sample times the
// units of it the target covers, w units in all.
func resampleRow(row []byte, w, c, w2 int, sums []uint64) {
	clear(sums)
	// base is where the sums of the target pixel being filled start, and room
	// the units it still takes. A source pixel is w2 units, no more than the
	// w of a target pixel, so it ends in that target or in the next.
	base, room := 0, w
	for j := range w {
		px := row[j*c : (j+1)*c]
		first := min(w2, room)
		addWeighted(sums[base:], px, uint64(first)) //nolint:gosec // Positive: room is, and so is w2.
		room -= first
		if room > 0 {
			continue
		}
		base, room = base+c, w
		if rest := w2 - first; rest > 0 {
			addWeighted(sums[base:], px, uint64(rest)) //nolint:gosec // Positive, tested.
			room -= rest
		}
	}
}

// addWeighted adds to the first len(px) sums the samples of px, each times
// weight.
func addWeighted(sums []uint64, px []byte, weight uint64) {
	sums = sums[:len(px)]
	for k, v := range px {
		sums[k] += uint64(v) * weight
	}
}
