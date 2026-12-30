package typeset

// Then returns the transform that applies m, then n. Each product is rounded
// before it is summed, so every architecture computes the same matrix.
func (m Matrix) Then(n Matrix) Matrix {
	return Matrix{
		A: float64(m.A*n.A) + float64(m.B*n.C),
		B: float64(m.A*n.B) + float64(m.B*n.D),
		C: float64(m.C*n.A) + float64(m.D*n.C),
		D: float64(m.C*n.B) + float64(m.D*n.D),
		E: float64(m.E*n.A) + float64(m.F*n.C) + n.E,
		F: float64(m.E*n.B) + float64(m.F*n.D) + n.F,
	}
}

// Apply returns p mapped by m.
func (m Matrix) Apply(p Point) Point {
	return Point{
		X: float64(m.A*p.X) + float64(m.C*p.Y) + m.E,
		Y: float64(m.B*p.X) + float64(m.D*p.Y) + m.F,
	}
}
