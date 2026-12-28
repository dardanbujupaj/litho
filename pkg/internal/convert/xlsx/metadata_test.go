package xlsx

import (
	"strings"
	"testing"
)

// TestRead_ServerFormats gives a number in General the currency format of the
// culture its value metadata names, and leaves one with a format of its own,
// one whose tuple names no culture, one of another kind of metadata, one of a
// record the part does not hold and one without a record.
func TestRead_ServerFormats(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{name: "S", xml: `<sheetData><row r="1">` +
		`<c r="A1" vm="1"><v>39591</v></c><c r="B1" vm="1" s="1"><v>1</v></c><c r="C1" vm="2"><v>1</v></c><c r="D1" vm="3"><v>1</v></c><c r="E1" vm="9"><v>1</v></c><c r="F1"><v>1</v></c><c r="G1" vm="4"><v>1</v></c><c r="H1" vm="1" t="str"><v>x</v></c>` +
		`</row></sheetData>`}},
		`<fonts><font><sz val="11"/><name val="Test Sans"/></font></fonts><cellXfs><xf/><xf numFmtId="1"/></cellXfs>`, "", "", nil)
	files["xl/metadata.xml"] = `<metadata xmlns="` + nsMain + `"><metadataTypes count="2"><metadataType name="XLDAPR"/><metadataType name="XLMDX"/></metadataTypes>` +
		`<mdxMetadata count="3"><mdx n="0" f="v"><t c="2" ct="en-US"><n x="1"/></t></mdx><mdx n="0" f="m"><t c="1"><n x="1"/></t></mdx><mdx n="0" f="v"><t c="2" ct="ja-JP"/></mdx></mdxMetadata>` +
		`<valueMetadata count="4"><bk><rc t="2" v="0"/></bk><bk><rc t="2" v="1"/></bk><bk><rc t="1" v="0"/></bk><bk><rc t="2" v="2"/></bk></valueMetadata></metadata>`
	const rels = "xl/_rels/workbook.xml.rels"
	files[rels] = strings.Replace(files[rels], `</Relationships>`, `<Relationship Id="rIdMeta" Type="`+relSheetMetadata+`" Target="metadata.xml"/></Relationships>`, 1)
	doc, _ := readBytes(t, zipFiles(t, files))
	for col, want := range []string{"[$$-409]#,##0.00;-[$$-409]#,##0.00", "0", "", "", "", "", "[$￥-411]#,##0;-[$￥-411]#,##0", ""} {
		c, _ := cellAt(doc.Sheets[0], 0, col)
		got := ""
		if c.Style != nil && c.Style.Format != "General" {
			got = c.Style.Format
		}
		if got != want {
			t.Errorf("column %d has the format %q, want %q", col, got, want)
		}
	}
}
