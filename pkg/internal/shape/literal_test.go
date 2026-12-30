package shape

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestParseNumber_ReadsALongLiteral checks that a number is read whatever
// the digits its producer wrote.
func TestParseNumber_ReadsALongLiteral(t *testing.T) {
	if v, ok := parseNumber("0." + strings.Repeat("3", 200)); !ok || v != 1.0/3 {
		t.Errorf("read %v, %v, want a third", v, ok)
	}
}

// TestBevelBands_NoScene checks that a shape without a scene has no bevel.
func TestBevelBands_NoScene(t *testing.T) {
	var s *Scene
	if bands, _, _, _ := s.bevelBands(nil, typeset.Rect{Width: 10, Height: 10}, 0, false, false, typeset.Black, Rim{}, false); bands != nil {
		t.Errorf("%d bands", len(bands))
	}
}
