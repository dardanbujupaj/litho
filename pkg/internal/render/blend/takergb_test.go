package blend

import (
	"slices"
	"testing"
)

// TestTakeRGB pins that converting a group where it lies gives the canvas
// converting it beside itself does, bit for bit, transparent pixels included, and
// that the CMYK group is then the sRGB group of that canvas and holds no second
// raster.
func TestTakeRGB(t *testing.T) {
	t.Parallel()
	const w, h = 7, 5
	for _, tc := range []struct {
		space   *Space
		inPlace bool
	}{{NewSpace(CMYK, "cmyk", nil), true}, {NewSpace(Gray, "grey", nil), false}, {nil, true}} {
		page := func() *Group {
			g, err := NewPageIn(w, h, tc.space, testBudget)
			if err != nil {
				t.Fatal(err)
			}
			for i := range w * h {
				if i%4 != 0 { // the others stay transparent
					v := float32(i) / (w * h)
					g.Paint(i%w, i/w, Normal, Components{v, 1 - v, v * v, v / 2}, 1, 0.3+v/2)
				}
			}
			return g
		}
		want, err := page().RGB(t.Context(), testBudget)
		if err != nil {
			t.Fatal(err)
		}
		g := page()
		plane := &g.Plane().Pix[0]
		got, err := g.TakeRGB(t.Context(), testBudget)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Pix, want.Pix) {
			t.Errorf("%v: another canvas than beside the group", tc.space.Kind())
		}
		if inPlace := plane == &got.Pix[0]; inPlace != tc.inPlace {
			t.Errorf("%v: converted where it lies %v, want %v", tc.space.Kind(), inPlace, tc.inPlace)
		}
		if tc.inPlace {
			if again, err := g.RGB(t.Context(), testBudget); err != nil || again != got || g.Space() != nil {
				t.Errorf("%v: the group is not the sRGB group of its canvas: %v", tc.space.Kind(), err)
			}
		}
	}
}
