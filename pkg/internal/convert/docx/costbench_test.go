package docx

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// BenchmarkMargins_StaticHeader lays out the margins of 200 pages whose
// header reads nothing of the page.
func BenchmarkMargins_StaticHeader(b *testing.B) {
	parts := map[string]string{
		"word/header1.xml": `<w:hdr ` + nsDecl + `>` + strings.Repeat(`<w:p><w:r><w:t>A line of the header</w:t></w:r></w:p>`, 5) + `</w:hdr>`,
		"word/footer1.xml": `<w:ftr ` + nsDecl + `><w:p><w:r><w:t>Static</w:t></w:r></w:p></w:ftr>`,
	}
	data := docx(b, headed(200), parts)
	testFonts(b)
	b.ReportAllocs()
	for b.Loop() {
		convertBytes(b, data, office.Options{})
	}
}
