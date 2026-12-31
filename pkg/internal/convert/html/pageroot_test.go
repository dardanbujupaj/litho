package html

import "testing"

// TestPageRule_RootProperties converts a document whose @page rule reads
// the custom properties of its root element, from a sheet and from the
// style attribute.
func TestPageRule_RootProperties(t *testing.T) {
	t.Parallel()
	doc := convertDoc(t, `<html style="--gap: 30pt"><style>
		:root { --w: 300pt; --title: "Report" }
		@page { size: var(--w) 200pt; margin: 40pt var(--gap); font: 10pt "Test Serif"; @top-left { content: var(--title) " " counter(page) } }
		body { margin: 0 } p { margin: 0 }
	</style><p>body</p>`, Options{PreferCSSPageSize: true})
	pg := doc.Pages[0]
	if pg.Width != 300 || pg.Height != 200 {
		t.Errorf("page %v by %v, want 300 by 200", pg.Width, pg.Height)
	}
	if x := find(t, pg, "body").x; !approx(x, 30, 0.01) {
		t.Errorf("text at %v, want 30", x)
	}
	if got := find(t, pg, "Report 1"); !approx(got.x, 30, 0.01) || got.y > 40 {
		t.Errorf("margin box %+v, want at 30 in the top margin", got)
	}
	if len(doc.Warnings) != 0 {
		t.Errorf("warnings %v, want none", doc.Warnings)
	}
}
