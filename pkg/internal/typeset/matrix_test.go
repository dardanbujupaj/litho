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

// TestMatrix_Bounds checks the box of a turned rectangle, and that the zero
// value stands for the identity only where it is asked to.
func TestMatrix_Bounds(t *testing.T) {
	t.Parallel()

	turn := Matrix{B: 1, C: -1}
	if got, want := turn.Then(Translate(100, 10)).Bounds(Rect{X: 1, Y: 2, Width: 3, Height: 4}), (Rect{X: 94, Y: 11, Width: 4, Height: 3}); got != want {
		t.Errorf("Bounds = %v, want %v", got, want)
	}
	if got := (Matrix{}).OrIdentity(); got != Identity {
		t.Errorf("the zero value stands for %v", got)
	}
	if got := turn.OrIdentity(); got != turn {
		t.Errorf("a transform given stands for %v", got)
	}
}
