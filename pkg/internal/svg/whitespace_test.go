package svg

import "testing"

// TestDraw_LineEndsAreSpaces locks that a line end in a text keeps the words
// around it apart, between tspans too, and that several with the spaces
// around them make one space.
func TestDraw_LineEndsAreSpaces(t *testing.T) {
	tests := []struct {
		name, src string
		probes    []probe
	}{
		{"words", "X\nX", []probe{{5, 46, black}, {15, 46, white}, {25, 46, black}, {35, 46, white}}},
		{"indented", "\n  X \n\t X\n", []probe{{5, 46, black}, {15, 46, white}, {25, 46, black}, {35, 46, white}}},
		{"tspans", "<tspan>X</tspan>\n<tspan>X</tspan>", []probe{{5, 46, black}, {15, 46, white}, {25, 46, black}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := `<svg width="100" height="100"><text y="50" font-family="Ahem" font-size="10">` + tt.src + `</text></svg>`
			checkProbes(t, draw(t, src, 100, 100), 10, tt.probes)
		})
	}
}
