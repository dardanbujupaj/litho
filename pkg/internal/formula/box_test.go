package formula

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestRingOps locks that a frame's path holds the edges of the sides that
// have a width, and no other: two rectangles only when all four do.
func TestRingOps(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		widths        [4]float64
		moves, points int
	}{
		{"all four", [4]float64{1, 1, 1, 1}, 2, 8},
		{"bottom", [4]float64{bottom: 1}, 1, 4},
		{"top and bottom", [4]float64{top: 1, bottom: 1}, 2, 8},
		{"left and bottom", [4]float64{left: 1, bottom: 1}, 1, 6},
	}
	for _, tt := range tests {
		outer := typeset.Rect{X: 2, Y: 3, Width: 20, Height: 10}
		inner := typeset.Rect{X: 2 + tt.widths[left], Y: 3 + tt.widths[top], Width: 20 - tt.widths[left] - tt.widths[right], Height: 10 - tt.widths[top] - tt.widths[bottom]}
		moves, points := 0, 0
		for _, op := range ringOps(outer, inner, tt.widths) {
			switch op.Kind {
			case typeset.MoveTo:
				moves++
				points++
			case typeset.LineTo:
				points++
			}
		}
		if moves != tt.moves || points != tt.points {
			t.Errorf("%s: %d subpaths of %d points, want %d of %d", tt.name, moves, points, tt.moves, tt.points)
		}
	}
}
