package ooxml

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestPartNestedTooDeepEndsTheConversion reads relationships and a theme
// nested past MaxConvertDepth through the readers that go on without a part
// they cannot read: the conversion ends with the limit to raise, rather than
// without the links, the pictures or the colors of the part.
func TestPartNestedTooDeepEndsTheConversion(t *testing.T) {
	t.Parallel()
	const levels = 20
	deep := strings.Repeat("<x>", levels) + strings.Repeat("</x>", levels)
	theme := strings.Replace(packageRels, "docProps/core.xml", "theme.xml", 1)
	theme = strings.Replace(theme, "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties", RelTheme, 1)
	for name, tc := range map[string]struct {
		part, xml string
		read      func(ctx context.Context, t *testing.T, p *Package)
	}{
		"relationships": {"word/_rels/document.xml.rels", deep, func(ctx context.Context, t *testing.T, p *Package) {
			if _, ok := p.RelationshipByID(ctx, "word/document.xml", "rId1"); ok {
				t.Error("a relationship read from a part nested too deep")
			}
		}},
		"theme": {"word/theme.xml", deep, func(ctx context.Context, t *testing.T, p *Package) {
			documentTheme(ctx, p, "word/document.xml")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := minimalPackage()
			files["word/_rels/document.xml.rels"] = theme
			files[tc.part] = tc.xml
			ctx, mem, end := limits.WithBudget(t.Context(), models.Limits{MaxConvertDepth: levels - 1})
			defer end()
			p, err := Open(ctx, buildZip(t, files))
			if err != nil {
				t.Fatal(err)
			}
			tc.read(ctx, t, p)
			if got := limits.Field(mem.Err()); got != "MaxConvertDepth" {
				t.Errorf("the conversion ends with %v, want the limit MaxConvertDepth", mem.Err())
			}
		})
	}
}
