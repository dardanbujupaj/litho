package office

import (
	"context"
	"errors"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/internal/typography/truetype"
)

// TestEmbeddedFonts_RefusesARestrictedCollection checks that a collection
// with a face whose licence forbids embedding is refused as a lone program
// is.
func TestEmbeddedFonts_RefusesARestrictedCollection(t *testing.T) {
	program := func(fsType uint16) []byte {
		return fontbuild.TrueType{
			PostScriptName: "Test",
			FSType:         fsType,
			Glyphs:         []fontbuild.Glyph{{Advance: 500}, {Advance: 500, Unicode: 'a'}},
		}.Build()
	}
	free, restricted := program(0), program(truetype.FSTypeRestricted)
	for name, tc := range map[string]struct {
		program []byte
		refused bool
	}{
		"free":       {program: fontbuild.Collection(free, free)},
		"restricted": {program: fontbuild.Collection(restricted), refused: true},
		"one of two": {program: fontbuild.Collection(free, restricted), refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			var set EmbeddedFonts
			err := set.Load(context.Background(), tc.program, "Test", false, false)
			if tc.refused && !errors.Is(err, ErrFontRestricted) || !tc.refused && err != nil {
				t.Errorf("error %v, want refused %v", err, tc.refused)
			}
		})
	}
}
