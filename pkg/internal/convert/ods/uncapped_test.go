package ods

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/text"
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

// TestRead_NothingIsLeftOut checks that a spreadsheet of thousands of each
// thing a table holds is read whole, without a warning.
func TestRead_NothingIsLeftOut(t *testing.T) {
	t.Parallel()
	const n = 5000
	long := strings.TrimSpace(strings.Repeat("long ", 10_000))
	spans := repeated(600, func(i int) string {
		return fmt.Sprintf(`<text:span text:style-name="%s">w</text:span>`, []string{"T1", "T2"}[i%2])
	})
	body := table("S", `<table:shapes>`+strings.Repeat(`<draw:rect svg:x="0in" svg:y="0in" svg:width="1in" svg:height="1in"/>`, n)+`</table:shapes>`+
		`<table:table-row><table:table-cell office:value-type="string"><office:annotation><dc:creator>Ada</dc:creator><text:p>`+long+`</text:p></office:annotation><text:p>`+long+`<text:s text:c="5000"/>`+spans+`</text:p></table:table-cell></table:table-row>`+
		repeated(n, func(i int) string {
			return `<table:table-row table:style-name="brk"><table:table-cell table:number-matrix-rows-spanned="1" table:number-matrix-columns-spanned="2" table:formula="of:=1" office:value-type="float" office:value="0"><text:p>1</text:p></table:table-cell>` +
				`<table:table-cell office:value-type="float" office:value="0"><office:annotation><text:p>n</text:p></office:annotation><table:detective><table:operation table:name="trace-precedents" table:index="1"/></table:detective><text:p>#N/A</text:p></table:table-cell></table:table-row>`
		})+
		`<calcext:conditional-formats>`+repeated(n, func(i int) string {
		return fmt.Sprintf(`<calcext:conditional-format calcext:target-range-address="S.A%d">`, i+1) + strings.Repeat(`<calcext:condition calcext:value="=1"/>`, 1+i/(n-1)*99) + `</calcext:conditional-format>`
	})+`</calcext:conditional-formats>`+
		`<calcext:sparkline-groups><calcext:sparkline-group><calcext:sparklines>`+repeated(n, func(i int) string {
		return fmt.Sprintf(`<calcext:sparkline calcext:cell-address="S.D%d" calcext:data-range="S.A1:S.B1"/>`, i+1)
	})+`</calcext:sparklines></calcext:sparkline-group></calcext:sparkline-groups>`)
	body = strings.Replace(body, `table:name="S"`, `table:name="S" table:style-name="ta1" table:print-ranges="`+strings.TrimSpace(strings.Repeat("S.A1:S.B2 ", 300))+`"`, 1) +
		repeated(1100, func(i int) string { return fmt.Sprintf(`<table:table table:name="T%d"/>`, i) })
	f := flat{
		auto: `<style:style style:name="ta1" style:family="table" style:master-page-name="Long"/>` +
			`<style:style style:name="brk" style:family="table-row"><style:table-row-properties fo:break-before="page"/></style:style>` +
			`<style:style style:name="T1" style:family="text"><style:text-properties fo:font-weight="bold"/></style:style>` +
			`<style:style style:name="T2" style:family="text"><style:text-properties fo:font-style="italic"/></style:style>`,
		master: `<style:master-page style:name="Long"><style:header><text:p>` + long + spans + `</text:p></style:header></style:master-page>`,
		body:   body,
	}
	doc, warnings, err := Read(t.Context(), f.bytes(), nil, office.Options{Comments: models.CommentsAnnotations})
	if err != nil || len(warnings) != 0 {
		t.Fatalf("%v, warnings %v", err, warnings)
	}
	sh := doc.Sheets[0]
	cell := sh.Rows[0].Cells[0]
	for _, c := range []struct {
		what      string
		got, want int
	}{
		{"sheets", len(doc.Sheets), 1101},
		{"drawings", len(sh.Drawings), 2 * n},
		{"bytes of the long cell", len(cell.Value.Text), len(long) + 5000 + 600},
		{"runs of the long cell", len(cell.Runs), 601},
		{"notes", len(sh.Notes), n + 1},
		{"bytes of the long note", len(sh.Notes[0].Comment.Text), len(long)},
		{"row breaks", len(sh.Page.RowBreaks), n},
		{"traces", len(sh.Traces), n},
		{"conditional formats", len(sh.Conditional), n},
		{"conditions of a format", len(sh.Conditional[n-1].Rules), 100},
		{"print areas", len(sh.Page.PrintAreas), 300},
		{"spans of the header", len(sh.HeaderFooter.Odd.Header[1]), 601},
	} {
		if c.got != c.want {
			t.Errorf("%d %s, want %d", c.got, c.what, c.want)
		}
	}
	if last := sh.Rows[n].Cells[1]; last.Value.Kind != sheet.Error {
		t.Errorf("the member of the last array formula reads %+v, want an error", last.Value)
	}
	if sh.Notes[n].Comment == nil {
		t.Error("the last note carries no comment")
	}
}

// TestRead_ShapeTextIsWhole checks that the text of a shape is read whole.
func TestRead_ShapeTextIsWhole(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("shape ", 3000)
	r := &reader{ctx: t.Context(), warned: map[string]bool{}}
	el, err := odf.ParseXML(t.Context(), []byte(`<draw:rect `+nsDecl+`><text:p>`+long+`<text:s text:c="9000"/>end</text:p><text:p>last</text:p></draw:rect>`))
	if err != nil {
		t.Fatal(err)
	}
	var runs []text.Run
	r.shapeRuns(el, sheet.Font{}, &runs, 0)
	var b strings.Builder
	for _, run := range runs {
		b.WriteString(run.Text)
	}
	if want := long + strings.Repeat(" ", 9000) + "endlast"; b.String() != want {
		t.Errorf("the shape's text holds %d bytes, want %d", b.Len(), len(want))
	}
}
