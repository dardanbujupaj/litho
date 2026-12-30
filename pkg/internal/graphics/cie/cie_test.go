package cie

import (
	"math"
	"testing"
)

// TestLabToXYZ checks the whites, the black, and the two branches of the inverse
// where they meet, L* 8 (ISO 32000-1, 8.6.5.4).
func TestLabToXYZ(t *testing.T) {
	t.Parallel()
	if got := LabToXYZ(100, 0, 0, D65); got != D65 {
		t.Errorf("L* 100 is %v, want the white %v", got, D65)
	}
	if got := LabToXYZ(0, 0, 0, D50); math.Abs(got[1]) > 1e-15 {
		t.Errorf("L* 0 is %v, want black", got)
	}
	cube, line := math.Pow(6.0/29, 3), 108.0/841*(6.0/29-4.0/29)
	if got := LabToXYZ(8, 0, 0, D50)[1]; math.Abs(got-cube) > 1e-15 || math.Abs(got-line) > 1e-15 {
		t.Errorf("L* 8 is Y %v, want %v on both branches", got, cube)
	}
}

// TestBradford checks that the two matrices undo each other to the seven digits
// they are published with.
func TestBradford(t *testing.T) {
	t.Parallel()
	for i, v := range Mul(BradfordInverse, Bradford) {
		want := 0.0
		if i%4 == 0 {
			want = 1
		}
		if math.Abs(v-want) > 1e-6 {
			t.Errorf("entry %d of the product is %v, want %v", i, v, want)
		}
	}
	if got := Apply([9]float64{1, 2, 3, 4, 5, 6, 7, 8, 9}, [3]float64{1, 10, 100}); got != [3]float64{321, 654, 987} {
		t.Errorf("Apply() = %v", got)
	}
}

// TestEncodeSRGB checks the ends, both branches and what is off [0, 1].
func TestEncodeSRGB(t *testing.T) {
	t.Parallel()
	for v, want := range map[float64]uint8{-1: 0, 0: 0, 0.0031308: 10, 0.2140411: 127, 1: 255, 2: 255, math.Inf(1): 255, math.NaN(): 0} {
		if got := EncodeSRGB(v); got != want {
			t.Errorf("EncodeSRGB(%v) = %d, want %d", v, got, want)
		}
	}
}
