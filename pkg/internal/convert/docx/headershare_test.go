package docx

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// headed returns a body of n pages whose section shows the header and the
// footer parts.
func headed(n int) string {
	return strings.Repeat(`<w:p><w:r><w:t>x</w:t></w:r><w:r><w:br w:type="page"/></w:r></w:p>`, n-1) + `<w:p><w:r><w:t>x</w:t></w:r></w:p>` +
		`<w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:footerReference w:type="default" r:id="rIdfooter1"/></w:sectPr>`
}

// TestMargins_NumberedHeader numbers the list of a header from its first item
// on every page.
func TestMargins_NumberedHeader(t *testing.T) {
	t.Parallel()
	item := `<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>item</w:t></w:r></w:p>`
	doc := convertBytes(t, docx(t, headed(3), map[string]string{
		"word/header1.xml": `<w:hdr ` + nsDecl + `>` + item + `</w:hdr>`,
		"word/footer1.xml": `<w:ftr ` + nsDecl + `><w:p><w:fldSimple w:instr="PAGE"><w:r><w:t>9</w:t></w:r></w:fldSimple></w:p></w:ftr>`,
		"word/numbering.xml": `<w:numbering ` + nsDecl + `><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:suff w:val="space"/><w:lvlText w:val="%1)"/></w:lvl></w:abstractNum>` +
			`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num></w:numbering>`,
	}), office.Options{})
	if len(doc.Pages) != 3 {
		t.Fatalf("%d pages, want 3", len(doc.Pages))
	}
	for i, pg := range doc.Pages {
		if got := pageText(pg); !strings.Contains(got, "1)") {
			t.Errorf("page %d prints %q, want the header's item numbered 1)", i+1, got)
		}
	}
}
