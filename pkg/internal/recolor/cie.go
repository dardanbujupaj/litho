package recolor

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/graphics/cie"
)

// d50 is the PCS illuminant.
var d50 = cie.D50

func mul3(m [9]float64, v [3]float64) [3]float64 { return cie.Apply(m, v) }

// adaptToD50 moves XYZ relative to the white point white to XYZ relative to
// D50, by the Bradford transform.
func adaptToD50(xyz, white [3]float64) [3]float64 {
	if white == d50 {
		return xyz
	}
	src := mul3(cie.Bradford, white)
	dst := mul3(cie.Bradford, d50)
	cone := mul3(cie.Bradford, xyz)
	for i := range cone {
		if src[i] != 0 {
			cone[i] *= dst[i] / src[i]
		}
	}
	return mul3(cie.BradfordInverse, cone)
}

func labToXYZ(l, a, b float64, white [3]float64) [3]float64 { return cie.LabToXYZ(l, a, b, white) }

// encodeLab writes Lab relative to D50 as an ICC Lab profile's data space
// holds it (ICC.1:2010, 6.3.4.2): L*/100, (a*+128)/255 and (b*+128)/255,
// clipped to the encoding's range.
func encodeLab(l, a, b float64, out []float64) {
	out[0] = clamp01(l / 100)
	out[1] = clamp01((a + 128) / 255)
	out[2] = clamp01((b + 128) / 255)
}

// xyzScale is the largest value the ICC XYZ encoding holds, 1 + 32767/32768
// (ICC.1:2010, 6.3.4.3).
const xyzScale = 1 + 32767.0/32768

// encodeXYZ writes XYZ relative to D50 as an [Endpoint] of [SpaceXYZ] holds
// it, unclipped.
func encodeXYZ(xyz [3]float64, out []float64) {
	for i, v := range xyz {
		out[i] = v / xyzScale
	}
}

func decodeXYZ(in []float64) [3]float64 {
	return [3]float64{in[0] * xyzScale, in[1] * xyzScale, in[2] * xyzScale}
}

func clamp01(v float64) float64 {
	return clamp(v, 0, 1)
}

func clamp(v, lo, hi float64) float64 {
	switch {
	case math.IsNaN(v) || v < lo:
		return lo
	case v > hi:
		return hi
	}
	return v
}
