package pdf

import (
	"context"
	"image"
	"math/rand/v2"
	"testing"
)

// TestSweptBoxesAreThoseOverEachPixel compares the owner told of each pixel with
// a look at every rectangle over it, for owners near one another, whose means
// are owners too, and far apart.
func TestSweptBoxesAreThoseOverEachPixel(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(8, 8))
	const w, h = 40, 30
	met := map[int]int{}
	for range 300 {
		rects, owners := make([]image.Rectangle, r.IntN(12)), make([]int, 12)
		apart := []int{1, 2, 1<<ownerHalf - 1, 1 << ownerHalf, 1<<24/4 - 1}[r.IntN(5)]
		for i := range rects {
			x, y := r.IntN(w), r.IntN(h)
			rects[i] = image.Rect(x, y, min(w, x+r.IntN(15)), min(h, y+r.IntN(15)))
			owners[i] = r.IntN(5) * apart
		}
		var got [h][w]int
		lastY, lastRight := 0, 0
		err := sweepBoxes(t.Context(), rects, owners, func(y, left, right, owner int) {
			if y < lastY || y == lastY && left < lastRight || left >= right {
				t.Fatalf("row %d from %d to %d comes after row %d to %d", y, left, right, lastY, lastRight)
			}
			lastY, lastRight = y, right
			for x := left; x < right; x++ {
				got[y][x] = owner + 3
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		for y := range h {
			for x := range w {
				want := noOwner
				for i, rect := range rects {
					switch {
					case !image.Pt(x, y).In(rect) || want == owners[i]:
					case want == noOwner:
						want = owners[i]
					default:
						want = manyOwners
					}
				}
				met[min(want, 0)]++
				if want == noOwner {
					want = -3 // not told
				}
				if got[y][x]-3 != want {
					t.Fatalf("pixel %d, %d: owner %d, want %d: %v of %v", x, y, got[y][x]-3, want, rects, owners)
				}
			}
		}
	}
	for _, owner := range []int{0, noOwner, manyOwners} {
		if met[owner] < 1000 {
			t.Errorf("%d pixels of owner %d, too few", met[owner], owner)
		}
	}
}

// TestSweptBoxesEndWithTheirContext stops at an ended context.
func TestSweptBoxesEndWithTheirContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := sweepBoxes(ctx, []image.Rectangle{image.Rect(0, 0, 1, 1)}, []int{0}, func(_, _, _, _ int) {}); err == nil {
		t.Error("the boxes are swept after their context ended")
	}
}
