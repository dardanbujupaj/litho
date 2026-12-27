package pdf

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typography/fontbuild"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_FontThatDoesNotEmbed locks that a font of the font
// directories litho cannot embed fails no conversion: the character it
// covers draws as one no font covers, with the warning, and a @font-face of
// it falls to the next family.
func TestConvert_FontThatDoesNotEmbed(t *testing.T) {
	t.Parallel()
	whole := fontbuild.TrueType{
		PostScriptName: "Placeholder", Family: "Placeholder", Subfamily: "Regular", NotdefAdvance: 500,
		Glyphs: []fontbuild.Glyph{{Name: "Omega", Unicode: 'Ω', Advance: 1000}},
	}.Build()
	for name, data := range map[string][]byte{
		"cmap of format 13": fontbuild.WithTable(whole, "cmap", fontbuild.ManyToOneCmap(0, 0x10FFFF, 1)),
		"no hmtx":           fontbuild.WithTable(whole, "hmtx", nil),
	} {
		dir := convertFontDir(t)
		if err := os.WriteFile(filepath.Join(dir, "placeholder.ttf"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		fonts := WithConvertFontDirs(dir)
		for format, c := range map[string]*Conversion{
			"html":      FromHTML(strings.NewReader("<p style='font-family: Placeholder'>Hi Ω</p>"), fonts),
			"font-face": FromHTML(strings.NewReader("<style>@font-face{font-family:P;src:url(placeholder.ttf)}</style><p style='font-family: P'>Hi Ω</p>"), fonts, WithResources(os.DirFS(dir))),
			"text":      FromText(strings.NewReader("Hi Ω"), fonts),
			"markdown":  FromMarkdown(strings.NewReader("Hi Ω"), fonts),
			"csv":       FromCSV(strings.NewReader("Hi Ω,1\n"), fonts),
		} {
			rep, err := c.WriteTo(context.Background(), &bytes.Buffer{})
			if err != nil {
				t.Errorf("%s, %s: %v", name, format, err)
				continue
			}
			missing := 0
			for _, w := range rep.Warnings {
				if w.Code == models.WarningMissingGlyph {
					missing++
				}
			}
			if missing != 1 {
				t.Errorf("%s, %s: %d missing-glyph warnings in %+v, want 1", name, format, missing, rep.Warnings)
			}
		}
	}
}
