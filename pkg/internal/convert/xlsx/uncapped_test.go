package xlsx

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
)

// repeated returns f(0) to f(n-1), one after another.
func repeated(n int, f func(i int) string) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(f(i))
	}
	return b.String()
}

// TestRead_NothingIsLeftOut checks that a sheet of thousands of each thing a
// worksheet holds is read whole, without a warning.
func TestRead_NothingIsLeftOut(t *testing.T) {
	t.Parallel()
	const n = 5000
	long := strings.Repeat("long ", 10_000) + "end"
	xml := `<sheetData>` + repeated(n, func(i int) string {
		return fmt.Sprintf(`<row r="%d"><c r="A%[1]d"><v>1</v></c><c r="B%[1]d"><f t="array" ref="B%[1]d">A%[1]d</f><v>1</v></c></row>`, i+1)
	}) +
		`<row r="5001"><c r="A5001"><f t="array" ref="A5001:A5002">B1:B2</f><v>1</v></c><c r="B5001" t="inlineStr"><is><t>` + long + `</t></is></c></row>` +
		`<row r="5002"><c r="A5002" t="inlineStr"><is><t>member</t></is></c></row></sheetData>` +
		repeated(n, func(i int) string {
			return fmt.Sprintf(`<conditionalFormatting sqref="A%d"><cfRule type="cellIs" operator="equal" priority="%[1]d"><formula>1</formula></cfRule></conditionalFormatting>`, i+1)
		}) +
		`<conditionalFormatting sqref="B1">` + strings.Repeat(`<cfRule type="cellIs" operator="equal" priority="1"><formula>1</formula></cfRule>`, 100) + `</conditionalFormatting>` +
		`<hyperlinks><hyperlink ref="A1:A5000" location="S!A1"/></hyperlinks>` +
		`<headerFooter><oddHeader>` + long + `</oddHeader></headerFooter>` +
		`<rowBreaks>` + repeated(n, func(i int) string { return fmt.Sprintf(`<brk id="%d" man="1"/>`, i+1) }) + `</rowBreaks>` +
		`<extLst><ext uri="{05C60535-1F16-4fd2-B633-F4F36F0B64E0}" xmlns:x14="` + nsX14 + `"><x14:sparklineGroups xmlns:xm="` + nsXM + `"><x14:sparklineGroup><x14:sparklines>` +
		repeated(n, func(i int) string {
			return fmt.Sprintf(`<x14:sparkline><xm:f>S!A1:B1</xm:f><xm:sqref>D%d</xm:sqref></x14:sparkline>`, i+1)
		}) + `</x14:sparklines></x14:sparklineGroup></x14:sparklineGroups></ext></extLst>`
	names := `<definedNames><definedName name="_xlnm.Print_Area" localSheetId="0">` + strings.Repeat("S!$A$1:$B$2,", 299) + `S!$A$1:$B$2</definedName></definedNames>`
	doc, warnings := readBytes(t, zipFiles(t, workbookFiles([]testSheet{{name: "S", xml: xml}}, minimalStyles, "", names, nil)))
	if len(warnings) != 0 {
		t.Errorf("warnings %v", warnings)
	}
	sh := doc.Sheets[0]
	for _, c := range []struct {
		what      string
		got, want int
	}{
		{"conditional formats", len(sh.Conditional), n + 1},
		{"rules of a format", len(sh.Conditional[n].Rules), 100},
		{"row breaks", len(sh.Page.RowBreaks), n},
		{"sparklines", len(sh.Drawings), n},
		{"print areas", len(sh.Page.PrintAreas), 300},
		{"characters of the header", len(sh.HeaderFooter.Odd.Header[1][0].Text), len(long)},
	} {
		if c.got != c.want {
			t.Errorf("%d %s, want %d", c.got, c.what, c.want)
		}
	}
	if c, _ := cellAt(sh, n-1, 0); c.Href != "#S!A1" {
		t.Errorf("the last cell of the hyperlink links to %q", c.Href)
	}
	if c, _ := cellAt(sh, n, 1); c.Value.Text != long {
		t.Errorf("the long cell holds %d bytes, want %d", len(c.Value.Text), len(long))
	}
	if c, _ := cellAt(sh, n+1, 0); c.Value.Kind != sheet.Error {
		t.Errorf("the member of the last array formula reads %+v, want an error", c.Value)
	}
}

// TestRead_CommentsAreWhole checks that a sheet's comments, a long one, a
// thread of many replies and those past ten thousand, are read whole.
func TestRead_CommentsAreWhole(t *testing.T) {
	t.Parallel()
	const n, replies = 10_100, 300
	long := strings.Repeat("c", 5000)
	files := workbookFiles([]testSheet{{
		name: "S",
		xml:  `<sheetData><row r="1"><c r="A1"><v>1</v></c></row></sheetData><pageSetup cellComments="atEnd"/>`,
		rels: `<Relationship Id="rIdC" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/comments" Target="../comments1.xml"/>` +
			`<Relationship Id="rIdT" Type="` + relThreadedComment + `" Target="../threadedComments/threadedComment1.xml"/>`,
	}}, minimalStyles, "", "", map[string]string{
		"xl/comments1.xml": `<comments ` + nsDecl + `><authors><author>Ada</author></authors><commentList>` +
			repeated(n, func(i int) string {
				return `<comment ref="A` + strconv.Itoa(i+1) + `" authorId="0"><text><t>` + long[:1+i/(n-1)*4999] + `</t></text></comment>`
			}) + `</commentList></comments>`,
		"xl/threadedComments/threadedComment1.xml": `<ThreadedComments xmlns="` + nsThreaded + `"><threadedComment ref="A1" id="{T}"><text>?</text></threadedComment>` +
			strings.Repeat(`<threadedComment ref="A1" parentId="{T}"><text>!</text></threadedComment>`, replies) + `</ThreadedComments>`,
	})
	doc, warnings, err := load(t.Context(), bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{Comments: models.CommentsAnnotations})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("%v, warnings %v", err, warnings)
	}
	notes := doc.Sheets[0].Notes
	if len(notes) != n || notes[n-1].Text != long || notes[n-1].Comment == nil || notes[n-1].Comment.Text != long {
		t.Errorf("%d notes, the last %+v", len(notes), notes[len(notes)-1].Comment)
	}
	if got := len(notes[0].Comment.Replies); got != replies {
		t.Errorf("%d replies, want %d", got, replies)
	}
}

// TestControls_LongListsAndCaptions checks that a list box lists every cell
// of its range to the last the sheet holds, and that a caption is whole.
func TestControls_LongListsAndCaptions(t *testing.T) {
	t.Parallel()
	const n = 3000
	caption := strings.TrimSpace(strings.Repeat("caption ", 200))
	files := workbookFiles([]testSheet{{
		name: "S",
		xml:  `<sheetData>` + repeated(n, func(i int) string { return fmt.Sprintf(`<row r="%d"><c r="A%[1]d"><v>%[1]d</v></c></row>`, i+1) }) + `</sheetData><legacyDrawing r:id="rIdV"/>`,
		rels: `<Relationship Id="rIdV" Type="` + relVMLDrawing + `" Target="../drawings/vmlDrawing1.vml"/>`,
	}}, minimalStyles, "", "", map[string]string{
		"xl/drawings/vmlDrawing1.vml": `<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:x="urn:schemas-microsoft-com:office:excel">` +
			`<v:shape><x:ClientData ObjectType="List"><x:Anchor>1, 0, 6, 0, 3, 0, 7, 0</x:Anchor><x:FmlaRange>$A$1:$A$1048576</x:FmlaRange></x:ClientData></v:shape>` +
			strings.Repeat(`<v:shape><v:textbox><div>`+caption+`</div></v:textbox><x:ClientData ObjectType="Checkbox"><x:Anchor>1, 0, 8, 0, 3, 0, 9, 0</x:Anchor></x:ClientData></v:shape>`, 1100) + `</xml>`,
	})
	doc, warnings, err := load(t.Context(), bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{FormFields: true})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("%v, warnings %v", err, warnings)
	}
	ds := doc.Sheets[0].Drawings
	if len(ds) != 1101 || ds[1100].Alt != caption {
		t.Fatalf("%d controls, the last captioned %q", len(ds), ds[len(ds)-1].Alt)
	}
	if o := ds[0].Field.Field.Options; len(o) != n || o[n-1] != strconv.Itoa(n) {
		t.Errorf("%d items, want %d", len(o), n)
	}
}

// TestControls_ChargesTheItems checks that a list over whole rows of empty
// cells is refused by the memory budget rather than read past it.
func TestControls_ChargesTheItems(t *testing.T) {
	t.Parallel()
	files := workbookFiles([]testSheet{{
		name: "S",
		xml:  `<sheetData><row r="100"><c r="A100"><v>1</v></c></row></sheetData><legacyDrawing r:id="rIdV"/>`,
		rels: `<Relationship Id="rIdV" Type="` + relVMLDrawing + `" Target="../drawings/vmlDrawing1.vml"/>`,
	}}, minimalStyles, "", "", map[string]string{
		"xl/drawings/vmlDrawing1.vml": `<xml xmlns:v="urn:schemas-microsoft-com:vml" xmlns:x="urn:schemas-microsoft-com:office:excel">` +
			`<v:shape><x:ClientData ObjectType="List"><x:Anchor>1, 0, 6, 0, 3, 0, 7, 0</x:Anchor><x:FmlaRange>$A$1:$XFD$100</x:FmlaRange></x:ClientData></v:shape></xml>`,
	})
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
	defer done()
	if _, _, err := load(ctx, bytes.NewReader(zipFiles(t, files)), testFonts(t), office.Options{FormFields: true}); err == nil || !errors.Is(mem.Err(), limits.ErrMemoryBudget) {
		t.Errorf("%v, the budget %v, want its refusal", err, mem.Err())
	}
}

// TestDrawing_DeepGroupsAndLongText checks that a shape inside forty groups
// is drawn, and that the text of a shape is read whole.
func TestDrawing_DeepGroupsAndLongText(t *testing.T) {
	t.Parallel()
	const xfrm = `<a:xfrm><a:off x="0" y="0"/><a:ext cx="10" cy="10"/><a:chOff x="0" y="0"/><a:chExt cx="10" cy="10"/></a:xfrm>`
	long := strings.Repeat("shape ", 3000)
	src := strings.Repeat(`<xdr:grpSp><xdr:grpSpPr>`+xfrm+`</xdr:grpSpPr>`, 40) +
		`<xdr:sp><xdr:spPr>` + xfrm + `<a:prstGeom prst="rect"/></xdr:spPr><xdr:txBody><a:p><a:r><a:t>` + long + `</a:t></a:r></a:p></xdr:txBody></xdr:sp>` + strings.Repeat(`</xdr:grpSp>`, 40)
	root, err := ooxml.Parse(t.Context(), []byte(`<xdr:wsDr xmlns:xdr="`+nsXDR+`" xmlns:a="`+ooxml.NSA+`">`+src+`</xdr:wsDr>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &reader{ctx: t.Context(), warned: map[string]bool{}}
	var leaves []leaf
	(&sheetReader{r: r, sh: &sheet.Sheet{Name: "S"}}).leaves("", root.Kids()[0], 0, 0, 1, 1, &leaves)
	if len(leaves) != 1 || len(r.warnings) != 0 {
		t.Fatalf("%d shapes, warnings %v", len(leaves), r.warnings)
	}
	if got := leaves[0].text.paras[0].runs[0].Text; got != long {
		t.Errorf("the shape's text holds %d bytes, want %d", len(got), len(long))
	}
}

// TestRead_ChargesTheSheets checks that the sheets of a workbook are charged
// to the memory budget, whose limit the error names.
func TestRead_ChargesTheSheets(t *testing.T) {
	t.Parallel()
	sheets := make([]testSheet, 1000)
	for i := range sheets {
		sheets[i] = testSheet{name: "S" + strconv.Itoa(i), xml: `<sheetData/>`}
	}
	data := zipFiles(t, workbookFiles(sheets, minimalStyles, "", "", nil))
	for limit, fail := range map[int64]bool{3 << 20: true, 64 << 20: false} {
		ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: limit})
		_, _, err := load(ctx, bytes.NewReader(data), testFonts(t), office.Options{})
		if (limits.Field(err) == "MaxConvertMemoryBytes") != fail || !fail && err != nil {
			t.Errorf("under %d bytes: %v, want failure %t", limit, err, fail)
		}
		done()
	}
}
