package slides

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
)

// builtFonts returns an index of one face of the ASCII characters built here,
// "Built Sans", so that a test runs without the fixture fonts.
func builtFonts(t testing.TB) *text.Fonts {
	t.Helper()
	face := fontbuild.TrueType{PostScriptName: "BuiltSans", Family: "Built Sans", Subfamily: "Regular", NotdefAdvance: 500}
	for c := ' '; c <= '~'; c++ {
		face.Glyphs = append(face.Glyphs, fontbuild.Glyph{Unicode: c, Advance: 500, Empty: c == ' '})
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sans.ttf"), face.Build(), 0o600); err != nil {
		t.Fatal(err)
	}
	fonts, err := text.NewFonts(t.Context(), nil, []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	return fonts
}

// convertBuilt converts doc with the built fonts.
func convertBuilt(t testing.TB, doc *Document, opts office.Options) *typeset.Document {
	t.Helper()
	out, err := Convert(t.Context(), doc, builtFonts(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
