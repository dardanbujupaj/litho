// Package cie holds the colorimetry the colour spaces of a PDF and ICC profiles
// share: the CIE white points, the 1976 L*a*b* space, the Bradford chromatic
// adaptation and the sRGB transfer function.
package cie

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/numeric"
)

// The XYZ of the CIE illuminants D50, the white of the ICC profile connection
// space (ICC.1:2010, 7.2.16), and D65, the white of sRGB (IEC 61966-2-1).
var (
	D50 = [3]float64{0.9642, 1.0, 0.8249}
	D65 = [3]float64{0.95047, 1.0, 1.08883}
)

// Bradford and BradfordInverse take XYZ to the cone response domain of the
// Bradford chromatic adaptation transform, the one ICC.1:2010, Annex E
// recommends, and back.
var (
	Bradford = [9]float64{
		0.8951, 0.2664, -0.1614,
		-0.7502, 1.7135, 0.0367,
		0.0389, -0.0685, 1.0296,
	}
	BradfordInverse = [9]float64{
		0.9869929, -0.1470543, 0.1599627,
		0.4323053, 0.5183603, 0.0492912,
		-0.0085287, 0.0400428, 0.9684867,
	}
)

// Mul multiplies two row-major 3x3 matrices.
func Mul(a, b [9]float64) [9]float64 {
	var out [9]float64
	for r := range 3 {
		for c := range 3 {
			out[r*3+c] = float64(a[r*3]*b[c]) + float64(a[r*3+1]*b[3+c]) + float64(a[r*3+2]*b[6+c])
		}
	}
	return out
}

// Apply multiplies a row-major 3x3 matrix by a vector.
func Apply(m [9]float64, v [3]float64) [3]float64 {
	return [3]float64{
		float64(m[0]*v[0]) + float64(m[1]*v[1]) + float64(m[2]*v[2]),
		float64(m[3]*v[0]) + float64(m[4]*v[1]) + float64(m[5]*v[2]),
		float64(m[6]*v[0]) + float64(m[7]*v[1]) + float64(m[8]*v[2]),
	}
}

// LabToXYZ converts CIE 1976 L*a*b* to XYZ, both relative to white, as ISO
// 32000-1, 8.6.5.4 states it for a Lab colour space.
func LabToXYZ(l, a, b float64, white [3]float64) [3]float64 {
	m := (l + 16) / 116
	return [3]float64{white[0] * labInverse(m+a/500), white[1] * labInverse(m), white[2] * labInverse(m-b/200)}
}

func labInverse(x float64) float64 {
	if x >= 6.0/29 {
		return x * x * x
	}
	return 108.0 / 841 * (x - 4.0/29)
}

// EncodeSRGB applies the sRGB transfer function of IEC 61966-2-1 to a linear
// value, clipped to [0, 1], and scales it to a byte. A NaN reads as 0.
func EncodeSRGB(v float64) uint8 {
	if !numeric.Positive(v) {
		return 0
	}
	v = min(v, 1)
	if v <= 0.0031308 {
		v *= 12.92
	} else {
		v = float64(1.055*detmath.Pow(v, 1/2.4)) - 0.055
	}
	return uint8(min(max(math.Round(v*255), 0), 255))
}
