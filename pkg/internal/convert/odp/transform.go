package odp

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// place returns the placement of a w by h box at the origin mapped by m:
// the box scaled by m's axis lengths about the mapped centre, the angle
// m turns the x axis clockwise, a vertical flip where m mirrors, and the
// shear left over once the rotation and the scale are taken out (m's
// linear part as a rotation after an upper triangular matrix), as a
// skew whose positive angle moves the box's top right of its bottom.
func place(m typeset.Matrix, w, h float64) placement {
	cx, cy := m.ApplyXY(w/2, h/2)
	sx := detmath.Hypot(m.A, m.B)
	det := float64(m.A*m.D) - float64(m.B*m.C)
	sy := 0.0
	if sx > 0 {
		sy = det / sx
	}
	rot := detmath.Atan2(m.B, m.A) * 180 / math.Pi
	if rot < 0 {
		rot += 360
	}
	if math.Abs(rot) < 1e-9 || math.Abs(rot-360) < 1e-9 {
		rot = 0
	}
	bw, bh := w*sx, h*math.Abs(sy)
	skew := 0.0
	if sx > 0 && sy != 0 {
		// The second column turned back by the rotation: its x is the
		// shear times sy; x' = x + k y moves the top, y up, left.
		sin, cos := m.B/sx, m.A/sx
		k := (float64(m.C*cos) + float64(m.D*sin)) / sy
		skew = detmath.Atan(-k) * 180 / math.Pi
		if math.Abs(skew) < 1e-9 {
			skew = 0
		}
	}
	return placement{box: typeset.Rect{X: cx - float64(bw/2), Y: cy - float64(bh/2), Width: bw, Height: bh}, rotation: rot, flipV: sy < 0, skew: skew}
}
