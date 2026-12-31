package docx

import (
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestConvert_LargestFontSize draws text at the largest size litho takes as
// the document asks, and larger text at it, with a warning.
func TestConvert_LargestFontSize(t *testing.T) {
	t.Parallel()
	for sz, want := range map[string]float64{"2880": 1440, "3276": 1440, "2400": 1200} {
		doc := convertBytes(t, docx(t, `<w:p><w:r><w:rPr><w:sz w:val="`+sz+`"/></w:rPr><w:t>A</w:t></w:r></w:p>`, nil), office.Options{})
		var sizes []float64
		var walk func([]typeset.Fragment)
		walk = func(frags []typeset.Fragment) {
			for _, f := range frags {
				switch v := f.(type) {
				case *typeset.Text:
					sizes = append(sizes, v.Size)
				case *typeset.Group:
					walk(v.Content)
				}
			}
		}
		for _, p := range doc.Pages {
			walk(p.Content)
		}
		if !slices.Equal(sizes, []float64{want}) {
			t.Errorf("w:sz %s draws text of %v points, want %v", sz, sizes, want)
		}
		warned := slices.ContainsFunc(doc.Warnings, func(w typeset.Warning) bool { return w.Message == text.LargerSize })
		if warned != (sz == "3276") {
			t.Errorf("w:sz %s: warnings %+v", sz, doc.Warnings)
		}
	}
}
