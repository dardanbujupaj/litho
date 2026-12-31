package docx

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// BenchmarkTree_StyledTable builds the tree of a table of 500 rows of eight
// cells, whose style formats its bands, its edges and its corners.
func BenchmarkTree_StyledTable(b *testing.B) {
	format := func(typ string) string {
		return `<w:tblStylePr w:type="` + typ + `"><w:rPr><w:b/></w:rPr><w:tcPr><w:tcBorders><w:top w:val="single" w:sz="8"/><w:insideV w:val="single" w:sz="4"/></w:tcBorders>` +
			`<w:shd w:val="clear" w:fill="DDEEFF"/><w:vAlign w:val="center"/></w:tcPr></w:tblStylePr>`
	}
	style := `<w:style w:type="table" w:styleId="Grid"><w:tblPr><w:tblStyleRowBandSize w:val="1"/><w:tblStyleColBandSize w:val="1"/></w:tblPr>` +
		format("band1Horz") + format("band2Horz") + format("band1Vert") + format("firstRow") + format("firstCol") + format("nwCell") + `</w:style>`
	row := `<w:tr>` + strings.Repeat(`<w:tc><w:p><w:r><w:t>cell</w:t></w:r></w:p></w:tc>`, 8) + `</w:tr>`
	benchTree(b, `<w:tbl><w:tblPr><w:tblStyle w:val="Grid"/><w:tblLook w:firstRow="1" w:firstColumn="1" w:noVBand="0" w:noHBand="0"/></w:tblPr><w:tblGrid>`+
		strings.Repeat(`<w:gridCol w:w="1000"/>`, 8)+`</w:tblGrid>`+strings.Repeat(row, 500)+`</w:tbl>`, map[string]string{"word/styles.xml": stylesPart(style)})
}

// BenchmarkTree_Text builds the tree of 2000 paragraphs of four runs, of one
// typeface.
func BenchmarkTree_Text(b *testing.B) {
	run := `<w:r><w:rPr><w:rFonts w:ascii="Test Sans" w:hAnsi="Test Sans" w:eastAsia="Test Sans" w:cs="Test Sans"/><w:b/></w:rPr><w:t xml:space="preserve">a few words </w:t></w:r>`
	benchTree(b, strings.Repeat(`<w:p>`+strings.Repeat(run, 4)+`</w:p>`, 2000), nil)
}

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

// benchTree builds the tree of a document of body and parts.
func benchTree(b *testing.B, body string, parts map[string]string) {
	pkg, err := ooxml.Open(context.Background(), docx(b, body, parts))
	if err != nil {
		b.Fatal(err)
	}
	fonts := testFonts(b)
	b.ReportAllocs()
	for b.Loop() {
		d, err := load(context.Background(), pkg, fonts, office.Options{})
		if err != nil {
			b.Fatal(err)
		}
		d.body(d.root)
		if d.err != nil {
			b.Fatal(d.err)
		}
	}
}
