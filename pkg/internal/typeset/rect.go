package typeset

import "github.com/gotenberg/litho/pkg/internal/numeric"

// Union returns the smallest rectangle that holds r and s.
func (r Rect) Union(s Rect) Rect {
	x0, y0 := min(r.X, s.X), min(r.Y, s.Y)
	x1, y1 := max(r.X+r.Width, s.X+s.Width), max(r.Y+r.Height, s.Y+s.Height)
	return Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// Intersect returns the overlap of r and s, false when they share no area.
func (r Rect) Intersect(s Rect) (Rect, bool) {
	x0, y0 := max(r.X, s.X), max(r.Y, s.Y)
	x1, y1 := min(r.X+r.Width, s.X+s.Width), min(r.Y+r.Height, s.Y+s.Height)
	w, h := x1-x0, y1-y0
	if !numeric.Positive(w) || !numeric.Positive(h) {
		return Rect{}, false
	}
	return Rect{X: x0, Y: y0, Width: w, Height: h}, true
}

// Grow returns r with every side moved out by d, or in for a negative d.
func (r Rect) Grow(d float64) Rect {
	return Rect{X: r.X - d, Y: r.Y - d, Width: r.Width + 2*d, Height: r.Height + 2*d}
}
