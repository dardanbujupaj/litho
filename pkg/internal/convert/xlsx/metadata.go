package xlsx

import (
	"cmp"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// relSheetMetadata is the relationship type of the metadata part (ECMA-376
// Part 1, 12.3.10).
const relSheetMetadata = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/sheetMetadata"

// metadataCost is what a record of the metadata part costs the conversion's
// budget.
const metadataCost = 32

// currencies returns the format of each value metadata record of the
// workbook, the value a server gave a cube function (ECMA-376 Part 1, 18.9):
// that of the currency of the culture its tuple names (18.9.14 t, ct), ""
// for a record without one. The part is read once, for the first cell with a
// record.
func (r *reader) currencies() []string {
	if r.metadataRead {
		return r.metadataFormats
	}
	r.metadataRead = true
	name := r.related(r.workbookPart, relSheetMetadata, "the metadata part", warn.Approximated, "the formats it gives the cells' values are left out")
	if name == "" {
		return nil
	}
	root, err := r.pkg.ParseXML(r.ctx, name, understood)
	if err != nil {
		if !r.stop(err) {
			r.warn(warn.PartMalformed, warn.Approximated, "the metadata of the cells' values does not parse: "+err.Error())
		}
		return nil
	}
	mem := limits.BudgetFrom(r.ctx)
	mdx := 0
	for i, t := range root.Child(nsMain, "metadataTypes").Kids() {
		if attr(t, "name") == "XLMDX" {
			mdx = i + 1
		}
	}
	var tuples []string
	for _, m := range root.Child(nsMain, "mdxMetadata").Kids() {
		if !mem.Take(1, metadataCost, "cell metadata") {
			return nil
		}
		code := ""
		if ct := attr(m.Child(nsMain, "t"), "ct"); ct != "" {
			code = numfmt.Code(models.Locale(ct), numfmt.CodeCurrencyDefault)
		}
		tuples = append(tuples, code)
	}
	for _, bk := range root.Child(nsMain, "valueMetadata").Kids() {
		if !mem.Take(1, metadataCost, "cell metadata") {
			return nil
		}
		code := ""
		for _, rc := range bk.Kids() {
			if v := intAttr(rc, "v", -1); rc.Is(nsMain, "rc") && intAttr(rc, "t", 0) == mdx && v >= 0 && v < len(tuples) {
				code = tuples[v]
			}
		}
		r.metadataFormats = append(r.metadataFormats, code)
	}
	return r.metadataFormats
}

// serverFormat gives cell, a number in the General format, the format of the
// record vm of its value's metadata, 1 for the first (ECMA-376 Part 1, 18.3.1.4
// c, vm).
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx: v2FxTestFiles/spreadsheet/Pivot3.xlsx holds a column of
//     CUBEVALUE in General, each tuple of the culture en-US: Excel prints
//     1272057.8878 as $1,272,057.89 and 39591 as $39,591.00.
func (r *reader) serverFormat(cell *sheet.Cell, vm int) {
	if cell.Value.Kind != sheet.Number || cell.Style != nil && !strings.EqualFold(cell.Style.Format, "General") {
		return
	}
	formats := r.currencies()
	if vm > len(formats) || formats[vm-1] == "" {
		return
	}
	k := serverStyle{style: cell.Style, format: formats[vm-1]}
	st := r.serverStyles[k]
	if st == nil {
		ns := r.doc.Default
		if own := cmp.Or(cell.Style, r.style(0)); own != nil {
			ns = *own
		}
		ns.Format = k.format
		st = &ns
		if r.serverStyles == nil {
			r.serverStyles = map[serverStyle]*sheet.Style{}
		}
		r.serverStyles[k] = st
	}
	cell.Style = st
}

// serverStyle is a cell's style with the format a server gave its value.
type serverStyle struct {
	style  *sheet.Style
	format string
}
