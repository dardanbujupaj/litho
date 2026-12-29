package jpx

import "context"

// Lifting parameters of the 9-7 irreversible filter, T.800 Table F.4.
const (
	liftAlpha = -1.586134342059924
	liftBeta  = -0.052980118572961
	liftGamma = 0.882911075530934
	liftDelta = 0.443506852043971
	liftK     = 1.230174104914001
)

// extension is the number of samples 1D_EXTR adds on each side: the largest
// minimum of T.800, Tables F.2 and F.3, which is 2 for the 5-3 filter and 4
// for the 9-7 one. Extending further changes nothing (F.3.7).
const extension = 4

// pseo is PSEO, the periodic symmetric extension of T.800, Equation (F-4): the
// index inside [i0, i1) whose value extends index i, for i1 - i0 >= 2.
func pseo(i, i0, i1 int) int {
	period := 2 * (i1 - i0 - 1)
	m := (i - i0) % period
	if m < 0 {
		m += period
	}
	return i0 + min(m, period-m)
}

// floorHalf returns floor(v / 2).
func floorHalf(v int) int {
	return v >> 1
}

// lift97 is one lifting step of Equation (F-7): from every second value of w,
// the first and last apart, it takes c times the sum of its two neighbours.
func lift97(w []float32, c float32) {
	for ; len(w) >= 3; w = w[2:] {
		w[1] -= float32(c * (w[0] + w[2]))
	}
}

// extend is 1D_EXTR (T.800, F.3.7) over e, a line between the [extension]
// samples on each side that it fills. The line starts at index i0 and has two
// samples or more.
func extend[T int32 | float32](e []T, i0 int) {
	n := len(e) - 2*extension
	i1 := i0 + n
	line := e[extension : extension+n]
	for j := range extension {
		e[j] = line[pseo(i0-extension+j, i0, i1)-i0]
		e[extension+n+j] = line[pseo(i1+j, i0, i1)-i0]
	}
}

// sr53 is 1D_SR with the 5-3 reversible filter (T.800, F.3.6 to F.3.8.1): it
// reconstructs in place the signal of indices [i0, i0 + len(e) - 2*extension),
// held in e from e[extension] on. The values on each side are scratch space.
func sr53(e []int32, i0 int) {
	n := len(e) - 2*extension
	if n == 0 {
		return
	}
	if n == 1 {
		if i0&1 == 1 {
			e[extension] /= 2
		}
		return
	}
	extend(e, i0)
	// e[first] holds index 2*floor(i0/2), and e[last] index 2*floor(i1/2).
	first := extension - i0&1
	last := first + 2*(floorHalf(i0+n)-floorHalf(i0))
	// F-5 on the even indices, then F-6 on the odd ones.
	for w := e[first-1 : last+2]; len(w) >= 3; w = w[2:] {
		w[1] -= (w[0] + w[2] + 2) >> 2
	}
	for w := e[first : last+1]; len(w) >= 3; w = w[2:] {
		w[1] += (w[0] + w[2]) >> 1
	}
}

// sr97 is 1D_SR with the 9-7 irreversible filter (T.800, F.3.6 to F.3.8.2):
// it reconstructs in place the signal of indices
// [i0, i0 + len(e) - 2*extension), held in e from e[extension] on. The values
// on each side are scratch space.
func sr97(e []float32, i0 int) {
	n := len(e) - 2*extension
	if n == 0 {
		return
	}
	if n == 1 {
		if i0&1 == 1 {
			e[extension] /= 2
		}
		return
	}
	extend(e, i0)
	// e[first] holds index 2*floor(i0/2), and e[last] index 2*floor(i1/2).
	first := extension - i0&1
	last := first + 2*(floorHalf(i0+n)-floorHalf(i0))
	// The six steps of Equation (F-7), each over the range F.3.8.2 gives it.
	for j := first - 2; j <= last+2; j += 2 {
		e[j] *= liftK
	}
	for j := first - 3; j <= last+3; j += 2 {
		e[j] *= 1 / liftK
	}
	lift97(e[first-3:last+4], liftDelta)
	lift97(e[first-2:last+3], liftGamma)
	lift97(e[first-1:last+2], liftBeta)
	lift97(e[first:last+1], liftAlpha)
}

// plane holds the coefficients of one tile-component in the arrangement the
// inverse transformation works on in place: the NLLL sub-band at the top
// left, and each level's HL, LH and HH sub-bands beside, below and diagonal
// to the level below it. ints or floats hold the values, row by row, for the
// reversible and irreversible paths.
type plane struct {
	stride int
	ints   []int32
	floats []float32
}

// reconstructLevel is 2D_SR (T.800, F.3.2) for one resolution level whose
// rectangle is [x0, x1) x [y0, y1), held at the top left of p with the level
// below it, lw x lh coefficients, in the corner. 2D_INTERLEAVE (F.3.3) puts
// low-pass coefficients at even coordinates and high-pass ones at odd; here
// each row, then each column, is interleaved into scratch space, filtered by
// 1D_SR, and written back in order, which is HOR_SR (F.3.4) then VER_SR
// (F.3.5) on the interleaved array. Adjacent columns are copied out and back
// together, a row at a time, since a column read alone misses the cache at
// every sample.
//
// HOR_SR filters each row apart from the others, and VER_SR each column, so
// workers share the rows of a pass, then its columns, each with scratch space
// of its own: every line goes through the same arithmetic as on one goroutine,
// and the plane comes out the same.
func reconstructLevel(ctx context.Context, p *plane, x0, y0, x1, y1, lw, lh int) error {
	if p.ints != nil {
		return reconstruct(ctx, p.ints, p.stride, x0, y0, x1-x0, y1-y0, lw, lh, sr53)
	}
	return reconstruct(ctx, p.floats, p.stride, x0, y0, x1-x0, y1-y0, lw, lh, sr97)
}

// columnBlock is the most columns a worker copies out of the plane at once,
// and maxBlockValues the most values their extended lines hold together, 1 MiB:
// columns too long for that are taken fewer at a time, down to one.
const (
	columnBlock    = 8
	maxBlockValues = 1 << 18
)

// reconstruct is [reconstructLevel] over the values s of a plane of the given
// stride, with sr the 1D_SR of the level's filter.
func reconstruct[T int32 | float32](ctx context.Context, s []T, stride, x0, y0, w, h, lw, lh int, sr func([]T, int)) error {
	nw := workersFor(h, int64(w)*int64(h))
	err := forEach(ctx, nw, nw, func(_, k int) error {
		ext := make([]T, w+2*extension)
		line := ext[extension : extension+w]
		for y := share(k, h, nw); y < share(k+1, h, nw); y++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			row := s[y*stride : y*stride+w]
			for j := range line {
				line[j] = row[deinterleaved(j, x0, lw)]
			}
			sr(ext, x0)
			copy(row, line)
		}
		return nil
	})
	if err != nil {
		return err
	}
	nw = workersFor(w, int64(w)*int64(h))
	return forEach(ctx, nw, nw, func(_, k int) error {
		x, end := share(k, w, nw), share(k+1, w, nw)
		pitch := h + 2*extension // from one extended column to the next in ext
		block := max(1, min(columnBlock, end-x, maxBlockValues/pitch))
		ext := make([]T, block*pitch) // fits int: one pitch, or at most maxBlockValues
		for ; x < end; x += block {
			if err := ctx.Err(); err != nil {
				return err
			}
			cols := min(block, end-x)
			for y := range h {
				from := deinterleaved(y, y0, lh) * stride
				for c, v := range s[from+x : from+x+cols] {
					ext[c*pitch+extension+y] = v
				}
			}
			for c := range cols {
				sr(ext[c*pitch:(c+1)*pitch], y0)
			}
			for y := range h {
				row := s[y*stride+x : y*stride+x+cols]
				for c := range row {
					row[c] = ext[c*pitch+extension+y]
				}
			}
		}
		return nil
	})
}

// deinterleaved returns where sample j of a line starting at index i0 lies
// before 2D_INTERLEAVE (F.3.3), its nlow low-pass coefficients followed by its
// high-pass ones: even indices take low-pass coefficients in order, odd ones
// high-pass.
func deinterleaved(j, i0, nlow int) int {
	if (i0+j)&1 == 0 {
		return j >> 1
	}
	return nlow + j>>1
}

// share returns where worker k of nw starts on n rows or columns, k*n/nw,
// formed in 64 bits: k*n passes a 32-bit int for a line of a few hundred
// million samples.
func share(k, n, nw int) int {
	return int(int64(k) * int64(n) / int64(nw)) // fits int: at most n, for k <= nw
}
