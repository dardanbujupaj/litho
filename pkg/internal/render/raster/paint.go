package raster

import "github.com/gotenberg/litho/pkg/internal/render/surface"

// PaintSolid composites the unpremultiplied colour r, g, b at constant alpha
// a onto dst through cov, source-over (the Normal blend mode, ISO 32000-1,
// 11.3.5): each pixel takes alpha a times its coverage, the shape and
// opacity terms of 11.3.7 multiplied. Pixels of cov outside dst are ignored.
// A nil cov or an a of 0 or less paints nothing, and an a above 1 counts as 1.
func PaintSolid(dst *surface.Canvas, cov *Coverage, r, g, b, a float32) {
	if cov == nil || a <= 0 {
		return
	}
	a = min(a, 1)
	for y := max(cov.Y, 0); y < min(cov.Y+cov.Height, dst.Height); y++ {
		at := (y - cov.Y) * cov.Width
		dst.BlendRow(cov.X, y, cov.A[at:at+cov.Width], r, g, b, a)
	}
}
