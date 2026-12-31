package glyph

import (
	"context"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// TestAGlyphPastItsBoundEndsTheReading pins that a glyph of more operators or
// components than a limit admits ends a reading that must lose nothing, with an
// error naming MaxStreamBytes, rather than draw empty, and draws once the limit
// is raised.
func TestAGlyphPastItsBoundEndsTheReading(t *testing.T) {
	t.Parallel()
	long := []fontbuild.Glyph{{Name: "A", Unicode: 'A', Mac: 'A', Advance: 600, Lines: 1 << 15}}
	type1, lengths := fontbuild.Type1{FontName: "TEST", Glyphs: long}.Build()
	composite := append(slices.Clone(glyphs), fontbuild.Glyph{Name: "Many", Advance: 600, Components: slices.Repeat([]uint16{1}, 5000)})
	for name, c := range map[string]struct {
		font ast.PdfDict
		code []byte
	}{
		"Type 1": {
			font: simpleFont("Type1", descriptor(32, "FontFile", type1, ast.PdfDict{
				"Length1": ast.PdfInt(lengths[0]), "Length2": ast.PdfInt(lengths[1]), "Length3": ast.PdfInt(lengths[2]),
			}), ast.PdfName("WinAnsiEncoding"), 600),
			code: []byte{'A'},
		},
		"CFF": {
			font: simpleFont("Type1", descriptor(32, "FontFile3", fontbuild.CFF{FontName: "TEST", Glyphs: long}.Build(),
				ast.PdfDict{"Subtype": ast.PdfName("Type1C")}), ast.PdfName("WinAnsiEncoding"), 600),
			code: []byte{'A'},
		},
		"TrueType": {
			font: cidTrueType(fontbuild.TrueType{PostScriptName: "T", Family: "T", Subfamily: "Regular", Glyphs: composite}.Build(), ast.PdfName("Identity")),
			code: []byte{0, 4},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			draw := func(lim models.Limits) (g Glyph, err error) {
				ctx, end := limits.Whole(context.Background())
				defer end(&err)
				f, err := Load(ctx, fileOf(t, []string{"null"}, document.WithLimits(lim)), c.font, Options{})
				if err != nil {
					t.Fatal(err)
				}
				return f.Glyph(ctx, f.Codes(c.code)[0])
			}
			if _, err := draw(models.Limits{}); limits.Field(err) != "MaxStreamBytes" {
				t.Errorf("under the default limits: %v, want an error naming MaxStreamBytes", err)
			}
			g, err := draw(models.Limits{MaxStreamBytes: 4 * limits.DefaultMaxStreamBytes})
			if _, drawn := g.Outline.Bounds(); err != nil || g.Unreadable || !drawn {
				t.Errorf("with the limit raised: drawn %v, unreadable %v, %v", drawn, g.Unreadable, err)
			}
		})
	}
}

// TestACollectionOfAnyCountDrawsItsFirstFace pins that an embedded collection
// draws its first face however many it holds.
func TestACollectionOfAnyCountDrawsItsFirstFace(t *testing.T) {
	t.Parallel()
	program := fontbuild.TrueType{PostScriptName: "T", Family: "T", Subfamily: "Regular", Glyphs: glyphs}.Build()
	collection := fontbuild.Collection(slices.Repeat([][]byte{program}, 1025)...)
	f := load(t, cidTrueType(collection, ast.PdfName("Identity")), Options{})
	if g := glyphOf(t, f, 0, 1); f.Source() != SourceEmbedded || width(t, g) != width(t, glyphOf(t, load(t, cidTrueType(program, ast.PdfName("Identity")), Options{}), 0, 1)) {
		t.Errorf("source %v, want the first face", f.Source())
	}
}
