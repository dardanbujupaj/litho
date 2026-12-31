package svg

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestDraw_TextAttributesNotDrawn locks the warnings of a text whose width or
// whose characters' angles are not drawn as stated, and their absence where
// what is stated changes nothing.
func TestDraw_TextAttributesNotDrawn(t *testing.T) {
	const (
		length = "textLength is not applied: the text keeps the width its font gives it"
		rotate = "the rotate attribute of a text is not applied: its characters are drawn upright"
	)
	tests := []struct {
		name, src string
		want      []string
	}{
		{"textLength", `<text textLength="40">X</text>`, []string{length}},
		{"textLength of a tspan", `<text>X<tspan textLength="4em">X</tspan></text>`, []string{length}},
		{"rotate", `<text rotate="0 45">XX</text>`, []string{rotate}},
		{"both, twice", `<text textLength="40" rotate="9">X</text><text textLength="40" rotate="9">X</text>`, []string{length, rotate}},
		{"no change", `<text textLength="0" rotate="0, 0.0">X</text><text textLength="" rotate="">X</text>`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var want []typeset.Warning
			for _, m := range tt.want {
				want = append(want, typeset.Warning{Code: warn.ContentUnsupported, Effect: warn.Approximated, Message: m})
			}
			if got := parse(t, `<svg font-family="Ahem">`+tt.src+`</svg>`).Warnings(); !slices.Equal(got, want) {
				t.Errorf("warnings %v, want %v", got, want)
			}
		})
	}
}
