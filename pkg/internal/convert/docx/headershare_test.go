package docx

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// headed returns a body of n pages whose section shows the header and the
// footer parts.
func headed(n int) string {
	return strings.Repeat(`<w:p><w:r><w:t>x</w:t></w:r><w:r><w:br w:type="page"/></w:r></w:p>`, n-1) + `<w:p><w:r><w:t>x</w:t></w:r></w:p>` +
		`<w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:footerReference w:type="default" r:id="rIdfooter1"/></w:sectPr>`
}

// TestMargins_Shared lays out once the header and the footer that read
// nothing of the page, gives each page links of its own, and lays out anew
// those that show its number.
func TestMargins_Shared(t *testing.T) {
	t.Parallel()
	const link = `<w:p><w:hyperlink r:id="rIdlink"><w:r><w:t>Site</w:t></w:r></w:hyperlink></w:p>`
	for name, tc := range map[string]struct {
		footer string
		shared bool
	}{
		"text":   {`<w:p><w:r><w:t>Static</w:t></w:r></w:p>`, true},
		"number": {`<w:p><w:fldSimple w:instr="PAGE"><w:r><w:t>9</w:t></w:r></w:fldSimple></w:p>`, false},
		"text box": {`<w:p><w:r><w:pict xmlns:v="urn:schemas-microsoft-com:vml"><v:shape style="width:90pt;height:40pt"><v:textbox><w:txbxContent>` +
			`<w:p><w:fldSimple w:instr="NUMPAGES"><w:r><w:t>9</w:t></w:r></w:fldSimple></w:p></w:txbxContent></v:textbox></v:shape></w:pict></w:r></w:p>`, false},
	} {
		b := build(t, headed(3), map[string]string{
			"word/header1.xml": `<w:hdr ` + nsDecl + ` >` + link + `</w:hdr>`,
			"word/footer1.xml": `<w:ftr ` + nsDecl + `>` + tc.footer + `</w:ftr>`,
			"word/_rels/header1.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
				`<Relationship Id="rIdlink" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="https://example.com/" TargetMode="External"/></Relationships>`,
		})
		b.d.releaseTree()
		p := b.d.newPages(b.secs)
		info := func(i int) layout.PageInfo { return layout.PageInfo{Index: i, Name: b.secs[0].name} }
		first := p.margins(info(0), 3)
		firstLinks := p.marginLinks(info(0))
		second := p.margins(info(1), 3)
		secondLinks := p.marginLinks(info(1))
		if len(first) == 0 || len(second) != len(first) || len(firstLinks) != 1 || len(secondLinks) != 1 {
			t.Fatalf("%s: %d and %d fragments, %d and %d links", name, len(first), len(second), len(firstLinks), len(secondLinks))
		}
		if shared := first[0] == second[0]; shared != tc.shared {
			t.Errorf("%s: margins shared %v, want %v", name, shared, tc.shared)
		}
		if a, b := firstLinks[0].Parent, secondLinks[0].Parent; a == nil || a == b {
			t.Errorf("%s: the links of two pages share the element %v", name, a)
		}
	}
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

// TestMeasured_SectionsAlike measures a header once for the sections of one
// page.
func TestMeasured_SectionsAlike(t *testing.T) {
	t.Parallel()
	sect := func(w string) string {
		return `<w:p><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:pgSz w:w="` + w + `" w:h="15840"/></w:sectPr></w:pPr></w:p>`
	}
	b := build(t, sect("12240")+sect("12240")+sect("10000")+sect("12240")+`<w:p/>`, map[string]string{
		"word/header1.xml": `<w:hdr ` + nsDecl + `><w:p><w:r><w:t>Head</w:t></w:r></w:p></w:hdr>`,
	})
	p := b.d.newPages(b.secs)
	if len(p.bands) != 2 {
		t.Errorf("%d headers measured, want one for each page width", len(p.bands))
	}
	for i, s := range b.secs {
		if s.headerH["default"] <= 0 {
			t.Errorf("section %d: header of height %v", i, s.headerH["default"])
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

// TestSectionStarts numbers the pages of sections as counting them one after
// the other does.
func TestSectionStarts(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	for range 500 {
		total := 1 + rng.IntN(12)
		var secs []*section
		var starts []int
		for i := range 1 + rng.IntN(6) {
			start := 1 + rng.IntN(total)
			if i > 0 {
				start = min(starts[i-1]+rng.IntN(3), total)
			}
			starts = append(starts, start)
			s := &section{index: i, start: start}
			if rng.IntN(6) == 0 {
				s.start = 0
			}
			if i > 0 && rng.IntN(3) == 0 {
				s.host = secs[i-1]
			}
			if rng.IntN(3) == 0 {
				s.pageStart = new(rng.IntN(20))
			}
			secs = append(secs, s)
		}
		p := &pages{secs: secs}
		for page := 1; page <= total; page++ {
			s, number := p.numbering(page, total)
			wantS, wantN, wantCount := countSections(secs, page, total)
			if s != wantS || number != wantN || p.sectionPages(page, total) != wantCount {
				t.Fatalf("page %d of %d: section %d, number %d, %d pages; want %d, %d, %d", page, total, slices.Index(secs, s), number, p.sectionPages(page, total), slices.Index(secs, wantS), wantN, wantCount)
			}
		}
	}
}

// countSections returns the section of page in a document of total pages,
// the page's number and the section's page count, walking the sections.
func countSections(secs []*section, page, total int) (owner *section, number, count int) {
	start := func(s *section) int {
		st := s.start
		if st == 0 {
			st = total + 1
		}
		if s.host != nil {
			st++
		}
		return st
	}
	last := 0
	for i, s := range secs {
		if start(s) <= page {
			last = i
		}
	}
	for i, s := range secs[:last+1] {
		if s.pageStart != nil {
			number = *s.pageStart - 1
			if s.host != nil {
				number++
			}
		}
		if i < last {
			number += max(start(secs[i+1])-start(s), 0)
		} else {
			number += page - min(start(s), page) + 1
		}
	}
	first, end := 1, total
	for _, s := range secs {
		if start(s) > page {
			end = min(end, start(s)-1)
			break
		}
		first = start(s)
	}
	return secs[last], number, max(end-first+1, 1)
}

// TestTableFormat_Shared makes the format of the inner cells of a table once,
// and gives a row the alignment any of its cells' formats set.
func TestTableFormat_Shared(t *testing.T) {
	t.Parallel()
	center := "center"
	f := tableFormat{conds: map[string]*condFormat{"firstCol": {tc: &cellProps{vAlign: &center}}}}
	look := tableLook{firstCol: true}
	for row := range 50 {
		var cells []cellRegions
		for col := range 20 {
			cells = append(cells, condRegions(look, 0, 0, condPlace{row, 50, col, 1, 20}))
			if cf := f.of(&cells[col]); cf.cell.vAlign != nil {
				t.Errorf("cell %d,%d takes the alignment of its row's formats", row, col)
			}
		}
		if got := f.row(cells); got.vAlign == nil || *got.vAlign != center {
			t.Errorf("row %d: alignment %v, want its first column's", row, got.vAlign)
		}
	}
	if len(f.made) != 9 {
		t.Errorf("%d formats made, want those of the corners, the edges and the inside", len(f.made))
	}
}

// bandBoxes returns boxes of a header that keep off each other, each of a
// left, a top, a width and a height.
func bandBoxes(boxes ...[4]float64) []pendingAnchor {
	var out []pendingAnchor
	for _, b := range boxes {
		st := css.Initial()
		st.Left, st.Top = css.Pts(b[0]), css.Pts(b[1])
		out = append(out, pendingAnchor{st: st, p: placement{w: b[2], h: b[3], noOverlap: true}, page: true, area: true})
	}
	return out
}

// TestClearBand moves a drawing until it meets none of those before it,
// however many times it meets the same ones, and stops once the conversion is
// canceled.
func TestClearBand(t *testing.T) {
	t.Parallel()
	var boxes [][4]float64
	for i := range 6 {
		boxes = append(boxes, [4]float64{200, float64(100 * i), 100, 100})
	}
	boxes = append(boxes, [4]float64{100, 0, 100, 600}, [4]float64{0, 0, 100, 600}, [4]float64{0, 0, 100, 50})
	d := &document{ctx: t.Context()}
	anchors := bandBoxes(boxes...)
	d.clearBand(anchors, 300)
	if last := anchors[len(anchors)-1].st; d.err != nil || last.Left != css.Pts(0) || last.Top != css.Pts(600) {
		t.Errorf("the last drawing comes to rest at %v, %v, want below the others at 0, 600", last.Left, last.Top)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d = &document{ctx: ctx}
	d.clearBand(bandBoxes(boxes...), 300)
	if !errors.Is(d.err, context.Canceled) {
		t.Errorf("canceled: error %v", d.err)
	}
}

// TestMargins_NotLaidOut leaves out, with one warning, a header that no font
// of the index draws.
func TestMargins_NotLaidOut(t *testing.T) {
	t.Parallel()
	b := build(t, headed(1), map[string]string{
		"word/header1.xml": `<w:hdr ` + nsDecl + `><w:p><w:r><w:t>Head</w:t></w:r></w:p></w:hdr>`,
	})
	none, err := text.NewFonts(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := b.d.newPages(b.secs)
	if b.d.fonts = none; p.margins(layout.PageInfo{}, 1) != nil {
		t.Error("a header drawn without a font")
	}
	b.d.newPages(b.secs)
	if ws := b.d.warnings; b.d.err != nil || len(ws) != 1 || ws[0].Code != warn.TextNotLaidOut || ws[0].Effect != warn.Omitted {
		t.Errorf("error %v, warnings %+v, want one for the header", b.d.err, ws)
	}
}
