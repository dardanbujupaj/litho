package surface

import (
	"slices"
	"testing"
)

// A row blends as its pixels do one by one, wherever it lies.
func TestBlendRowBlendsAsBlendOver(t *testing.T) {
	t.Parallel()
	const w, h = 5, 3
	cov := []float32{0.25, 0, 1, -1, 0.5, 1e-40, 2}
	for _, a := range []float32{1, 0.5, 1e-30} {
		for y := -1; y <= h; y++ {
			for x := -len(cov) - 1; x <= w+1; x++ {
				row, one := testCanvas(t, w, h), testCanvas(t, w, h)
				row.BlendRow(x, y, cov, 0.9, 0.4, 0.1, a)
				for i, v := range cov {
					if v > 0 {
						one.BlendOver(x+i, y, 0.9, 0.4, 0.1, a*v)
					}
				}
				if !slices.Equal(row.Pix, one.Pix) {
					t.Fatalf("row at (%d, %d), alpha %v = %v, want %v", x, y, a, row.Pix, one.Pix)
				}
			}
		}
	}
}

func testCanvas(t *testing.T, w, h int) *Canvas {
	t.Helper()
	c, err := NewCanvas(w, h, int64(w)*int64(h))
	if err != nil {
		t.Fatal(err)
	}
	c.Fill(0.2, 0.6, 0.8, 0.75)
	return c
}
