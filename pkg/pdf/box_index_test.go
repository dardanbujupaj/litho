package pdf

import (
	"math"
	"math/rand/v2"
	"testing"
)

// randomSide returns a side of a box between 0 and 100, often one other boxes
// share, and now and then one no page has.
func randomSide(r *rand.Rand) float64 {
	switch r.IntN(40) {
	case 0:
		return math.NaN()
	case 1:
		return math.Inf(1 - 2*r.IntN(2))
	}
	if r.IntN(2) == 0 {
		return float64(r.IntN(101))
	}
	return 100 * r.Float64()
}

// randomBox returns a box of random sides, small ones for the most part, some
// of them empty along an axis and some with their sides exchanged.
func randomBox(r *rand.Rand) [4]float64 {
	x, y := randomSide(r), randomSide(r)
	if r.IntN(8) == 0 {
		return [4]float64{x, y, randomSide(r), randomSide(r)}
	}
	return [4]float64{x, y, x + float64(r.IntN(4))*r.Float64(), y + float64(r.IntN(4))*r.Float64()}
}

// TestBoxIndexFindsWhatAPlainSearchFinds asks an index what lies where while
// boxes are added to it, and expects the answers a look at each box gives.
func TestBoxIndexFindsWhatAPlainSearchFinds(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 1))
	found := 0
	for _, n := range []int{0, 1, 7, 8, 9, 17, 100, 1000} {
		boxes := make([][4]float64, n)
		for i := range boxes {
			boxes[i] = randomBox(r)
		}
		x := newBoxIndex(boxes)
		for added := 0; ; added = min(n, added+1+n/50) {
			x.addTo(added)
			for range 20 {
				q := randomBox(r)
				for name, holds := range map[string]func(box [4]float64) bool{
					"meets":  func(box [4]float64) bool { return boxesMeet(q, box) },
					"within": func(box [4]float64) bool { return boxWithin(q, box, 0.5) },
				} {
					want := false
					for _, box := range boxes[:added] {
						want = want || holds(box)
					}
					if got := x.any(holds); got != want {
						t.Fatalf("%d of %d boxes: %v %s one of them: %v, want %v", added, n, q, name, got, want)
					}
					if want {
						found++
					}
				}
			}
			if added == n {
				break
			}
		}
	}
	if found == 0 {
		t.Error("no search found a box")
	}
}

// TestBoxIndexPassesOverMostBoxes counts the boxes and the parts an index looks
// at for a box that meets none, among boxes that reach round it from every side
// as far as they can: it looks at more of them as their count grows, but at a
// smaller share.
func TestBoxIndexPassesOverMostBoxes(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 3))
	looks := func(n int) int {
		boxes := make([][4]float64, n)
		for i := range boxes {
			a, b, c, d := 100*r.Float64(), 100*r.Float64(), 100*r.Float64(), 100*r.Float64()
			box := [4]float64{min(a, b), min(c, d), max(a, b), max(c, d)}
			// One side stays clear of the square from 45 to 55.
			switch side := i % 4; side {
			case 0, 1:
				box[side+2] = 45 * r.Float64()
				box[side] = box[side+2] * r.Float64()
			default:
				box[side-2] = 55 + 45*r.Float64()
				box[side] = box[side-2] + (100-box[side-2])*r.Float64()
			}
			boxes[i] = box
		}
		x := newBoxIndex(boxes)
		x.addTo(n)
		count := 0
		for range 50 {
			at := [2]float64{45 + 9*r.Float64(), 45 + 9*r.Float64()}
			q := [4]float64{at[0], at[1], at[0] + 1, at[1] + 1}
			if x.any(func(box [4]float64) bool { count++; return boxesMeet(q, box) }) {
				t.Fatalf("%v meets a box", q)
			}
		}
		return count / 50
	}
	few, many := looks(1<<10), looks(1<<14)
	if many > 1<<14/10 || many > 6*few {
		t.Errorf("a search looks at %d of %d boxes and at %d of %d", few, 1<<10, many, 1<<14)
	}
}
