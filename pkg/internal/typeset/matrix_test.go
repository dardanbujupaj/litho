package typeset

import "testing"

// TestMatrix_Then checks that a point mapped by the product of two
// transforms is where the first, then the second, take it.
func TestMatrix_Then(t *testing.T) {
	turn, shift := Matrix{B: 1, C: -1}, Matrix{A: 2, D: 2, E: 10, F: 20}
	p := Point{X: 3, Y: 4}
	if got := turn.Apply(p); got != (Point{X: -4, Y: 3}) {
		t.Errorf("turned to %v, want {-4 3}", got)
	}
	if got, want := turn.Then(shift).Apply(p), (Point{X: 2, Y: 26}); got != want {
		t.Errorf("turned, then moved to %v, want %v", got, want)
	}
	if got := turn.Then(Identity); got != turn {
		t.Errorf("%v, want %v", got, turn)
	}
}
