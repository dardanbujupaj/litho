package typeset

import (
	"math"
	"testing"
)

func TestRGB(t *testing.T) {
	t.Parallel()

	if got, want := RGB(0xff0033), (Color{R: 1, B: 0.2, A: 1}); got != want {
		t.Errorf("RGB = %v, want %v", got, want)
	}
}

// TestLight checks the sRGB transfer function at its ends and on both sides
// of its linear toe, and that one direction undoes the other.
func TestLight(t *testing.T) {
	t.Parallel()

	for _, c := range [][2]float64{{0, 0}, {0.04, 0.04 / 12.92}, {0.5, 0.21404114048}, {1, 1}} {
		if got := LinearLight(c[0]); math.Abs(got-c[1]) > 1e-10 {
			t.Errorf("LinearLight(%v) = %v, want %v", c[0], got, c[1])
		}
		if got := EncodeLight(c[1]); math.Abs(got-c[0]) > 1e-10 {
			t.Errorf("EncodeLight(%v) = %v, want %v", c[1], got, c[0])
		}
	}
}

func TestShiftOutlines(t *testing.T) {
	t.Parallel()

	got := ShiftOutlines([]Outline{{Dest: Dest{Page: 1}, Kids: []Outline{{Dest: Dest{Page: 2}}}}}, 3)
	if got[0].Dest.Page != 4 || got[0].Kids[0].Dest.Page != 5 {
		t.Errorf("pages %d and %d, want 4 and 5", got[0].Dest.Page, got[0].Kids[0].Dest.Page)
	}
}
