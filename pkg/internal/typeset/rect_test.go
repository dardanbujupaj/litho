package typeset

import (
	"math"
	"testing"
)

func TestRect(t *testing.T) {
	t.Parallel()

	a, b := Rect{X: 0, Y: 0, Width: 10, Height: 10}, Rect{X: 5, Y: 6, Width: 10, Height: 2}
	if got, want := a.Union(b), (Rect{Width: 15, Height: 10}); got != want {
		t.Errorf("Union = %v, want %v", got, want)
	}
	if got, ok := a.Intersect(b); !ok || got != (Rect{X: 5, Y: 6, Width: 5, Height: 2}) {
		t.Errorf("Intersect = %v, %t", got, ok)
	}
	for _, r := range []Rect{{X: 10, Width: 5, Height: 5}, {X: 20, Y: 20, Width: 1, Height: 1}, {Width: math.NaN(), Height: 5}} {
		if got, ok := a.Intersect(r); ok || got != (Rect{}) {
			t.Errorf("Intersect(%v) = %v, %t, want none", r, got, ok)
		}
	}
	if got, want := b.Grow(1), (Rect{X: 4, Y: 5, Width: 12, Height: 4}); got != want {
		t.Errorf("Grow = %v, want %v", got, want)
	}
}
