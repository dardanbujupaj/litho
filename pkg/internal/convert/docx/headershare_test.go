package docx

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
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

// TestContent_Charged refuses the grid of a header's table past the memory
// budget, and gives back what a header it builds held.
func TestContent_Charged(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		cells int
		want  string
	}{"small": {1, ""}, "wide": {4000, "MaxConvertMemoryBytes"}} {
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
		pkg, err := ooxml.Open(ctx, docx(t, headed(1), map[string]string{
			"word/header1.xml": `<w:hdr ` + nsDecl + `><w:tbl><w:tr>` + strings.Repeat(`<w:tc><w:tcPr><w:gridSpan w:val="1000"/></w:tcPr><w:p/></w:tc>`, tc.cells) + `</w:tr></w:tbl><w:p/></w:hdr>`,
		}))
		if err != nil {
			t.Fatal(err)
		}
		d, err := load(ctx, pkg, testFonts(t), office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		secs := d.body(d.root)
		d.releaseTree()
		p := &pages{d: d, secs: secs}
		part := secs[0].headers["default"]
		p.content(secs[0], part, &fieldValues{})
		held := mem.Held()
		p.content(secs[0], part, &fieldValues{})
		if got := limits.Field(d.err); got != tc.want {
			t.Errorf("%s: %v, want the field %q", name, d.err, tc.want)
		}
		if now := mem.Held(); now != held {
			t.Errorf("%s: %d bytes held after a page more, %d before", name, now, held)
		}
		done()
	}
}
