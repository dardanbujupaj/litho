package xlsx

import (
	"bytes"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestConvert_LargerTilesAreWarned checks that a shape whose picture fill repeats
// more often than one may says that its tiles are larger.
func TestConvert_LargerTilesAreWarned(t *testing.T) {
	t.Parallel()
	for scale, want := range map[string]int{"100": 1, "100000": 0} {
		files := workbookFiles([]testSheet{{
			name: "S", xml: `<sheetData/><drawing r:id="rIdD"/>`,
			rels: `<Relationship Id="rIdD" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing" Target="../drawings/drawing1.xml"/>`,
		}}, minimalStyles, "", "", map[string]string{
			"xl/drawings/drawing1.xml": `<xdr:wsDr ` + drawingNS + `><xdr:absoluteAnchor><xdr:pos x="0" y="0"/><xdr:ext cx="6350000" cy="6350000"/>` +
				`<xdr:sp><xdr:nvSpPr><xdr:cNvPr id="2" name="T"/><xdr:cNvSpPr/></xdr:nvSpPr><xdr:spPr><a:prstGeom prst="rect"/><a:blipFill><a:blip r:embed="rIdImg"/><a:tile sx="` + scale + `" sy="` + scale + `"/></a:blipFill></xdr:spPr></xdr:sp>` +
				`<xdr:clientData/></xdr:absoluteAnchor></xdr:wsDr>`,
			"xl/drawings/_rels/drawing1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
				`<Relationship Id="rIdImg" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/image" Target="../media/image1.png"/></Relationships>`,
			"xl/media/image1.png": pngBytes(t),
		})
		doc, err := Convert(t.Context(), bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{})
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for _, w := range doc.Warnings {
			if w.Code == warn.LimitReached && w.Effect == warn.Approximated {
				got++
			}
		}
		if got != want {
			t.Errorf("tiles at %s of 100000: warnings %+v, want %d", scale, doc.Warnings, want)
		}
	}
}
