package docx

import "github.com/gotenberg/litho/pkg/internal/css"

// condOrder ranks the conditional formats of a table style in the order
// Word lays them over each other, each later one over the earlier
// (MS-OI29500, note a on 17.7.6.6): the whole table, the row bands, the
// column bands, the first and last columns, the first and last rows, then
// the four corner cells. The clause puts the column bands under the row
// bands and the rows under the columns; Word does the reverse.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/conditionalstyles-tbllook.docx: in a
//     table banding both rows and columns, whose bands all shade, Word
//     paints the column bands' fills; the header row's fill runs over the
//     band columns, the first and last columns' fills down their rows,
//     each corner its own fill.
var condOrder = [...]string{
	"wholeTable",
	"band1Horz", "band2Horz",
	"band1Vert", "band2Vert",
	"firstCol", "lastCol",
	"firstRow", "lastRow",
	"nwCell", "neCell", "swCell", "seCell",
}

// condPlace is where a cell sits in its table: its row of nrows, its
// first grid column and how many it spans of ncols.
type condPlace struct {
	row, nrows, col, span, ncols int
}

// condRegion is a conditional format that applies to a cell and the edges
// of its region the cell lies on: the row, column, band or corner the
// format covers.
type condRegion struct {
	typ                      string
	top, bottom, left, right bool
}

// condRegions returns the conditional formats that apply to the cell at
// at, in [condOrder], under the table's tblLook and band sizes (17.7.6,
// 17.4.56). A band size of 0 bands nothing. The row bands skip a header
// row, the column bands a first column (17.7.6.5, 17.7.6.7). A corner
// applies only where both its row and its column are on (MS-OI29500, note
// b on 17.4.55).
func condRegions(look tableLook, rowBand, colBand int, at condPlace) cellRegions {
	first, last := at.row == 0, at.row == at.nrows-1
	firstCol, lastCol := at.col == 0, at.col+at.span >= at.ncols
	var out cellRegions
	add := func(typ string, top, bottom, left, right bool) {
		out.at[out.n] = condRegion{typ, top, bottom, left, right}
		out.n++
	}
	add("wholeTable", first, last, firstCol, lastCol)
	if !look.noHBand && rowBand > 0 {
		if b := at.row - boolInt(look.firstRow); b >= 0 {
			add([...]string{"band1Horz", "band2Horz"}[(b/rowBand)%2], b%rowBand == 0, (b+1)%rowBand == 0 || last, firstCol, lastCol)
		}
	}
	if !look.noVBand && colBand > 0 {
		if v := at.col - boolInt(look.firstCol); v >= 0 {
			add([...]string{"band1Vert", "band2Vert"}[(v/colBand)%2], first, last, v%colBand == 0, (v+at.span)%colBand == 0 || lastCol)
		}
	}
	if look.firstCol && firstCol {
		add("firstCol", first, last, true, true)
	}
	if look.lastCol && lastCol {
		add("lastCol", first, last, true, true)
	}
	if look.firstRow && first {
		add("firstRow", true, true, firstCol, lastCol)
	}
	if look.lastRow && last {
		add("lastRow", true, true, firstCol, lastCol)
	}
	for _, c := range [...]struct {
		typ string
		on  bool
	}{
		{"nwCell", look.firstRow && look.firstCol && first && firstCol},
		{"neCell", look.firstRow && look.lastCol && first && lastCol},
		{"swCell", look.lastRow && look.firstCol && last && firstCol},
		{"seCell", look.lastRow && look.lastCol && last && lastCol},
	} {
		if c.on {
			add(c.typ, true, true, true, true)
		}
	}
	return out
}

// maxRegions is the most conditional formats a cell takes: the whole table, a
// band each way, the four edges and the four corners.
const maxRegions = 11

// cellRegions are the conditional formats of a cell, in [condOrder].
type cellRegions struct {
	n  int
	at [maxRegions]condRegion
}

// all returns the formats of r.
func (r *cellRegions) all() []condRegion { return r.at[:r.n] }

// tableFormat is what the style of a table gives its cells: the properties of
// all of them, with the table's own borders and shading, and the conditional
// formats.
type tableFormat struct {
	base  cellFormat
	conds map[string]*condFormat
	// made holds the format of the cells of each set of regions: a table has
	// a few, however many its cells.
	made map[cellRegions]*cellFormat
}

// cellFormat is the format a table gives a cell before the cell's row and the
// cell itself: nothing writes to it once made.
type cellFormat struct {
	cell    cellProps
	cond    cond
	borders map[string]*borderSpec
	shading *css.Color
}

// of returns the format of the cells of the regions r: each conditional
// format laid over the ones before, but its vAlign, tcMar and noWrap, which
// are the row's ([tableFormat.row]).
func (f *tableFormat) of(r *cellRegions) *cellFormat {
	if cf := f.made[*r]; cf != nil {
		return cf
	}
	out := f.base
	for _, region := range r.all() {
		cf := f.conds[region.typ]
		if cf == nil {
			continue
		}
		if cf.tc != nil {
			own := *cf.tc
			own.borders = regionBorders(cf.tc.borders, region)
			own.vAlign, own.margins, own.noWrap = nil, nil, nil
			out.cell = out.cell.merge(&own)
		}
		out.cond.ppr = out.cond.ppr.merge(cf.ppr)
		out.cond.rpr = out.cond.rpr.merge(cf.rpr)
		if cf.tbl != nil {
			out.borders = mergeBorders(out.borders, cf.tbl.borders)
			if cf.tbl.shading != nil {
				out.shading = cf.tbl.shading
			}
		}
	}
	if f.made == nil {
		f.made = map[cellRegions]*cellFormat{}
	}
	f.made[*r] = &out
	return &out
}

// row returns the vAlign, tcMar and noWrap the conditional formats of any
// cell of a row give all its cells, later ones of [condOrder] over earlier
// ones: Word sets them on whole rows, even those of a column or a corner
// (MS-OI29500, note a on 17.7.6.8).
func (f *tableFormat) row(cells []cellRegions) cellProps {
	var out cellProps
	if len(f.conds) == 0 {
		return out
	}
	on := map[string]bool{}
	for i := range cells {
		for _, r := range cells[i].all() {
			on[r.typ] = true
		}
	}
	for _, typ := range condOrder {
		if cf := f.conds[typ]; on[typ] && cf != nil && cf.tc != nil {
			out = out.merge(&cellProps{vAlign: cf.tc.vAlign, margins: cf.tc.margins, noWrap: cf.tc.noWrap})
		}
	}
	return out
}

// regionBorders returns the cell borders a conditional format's tcBorders
// b give a cell on the edges r names: its top, bottom, left and right
// borders on the region's edges, its insideH and insideV between the
// region's cells (17.7.6.8, 17.4.66). The diagonals apply to every cell.
//
// # Corpus evidence
//
//   - libreoffice/docx ooxmlexport/conditionalstyles-tbllook.docx: a
//     first column whose format states a bottom border, no top and no
//     insideH prints no line between its cells; a header row whose format
//     states no insideV prints no line between its cells, under a table
//     style whose insideV draws one between the other rows' cells.
func regionBorders(b map[string]*borderSpec, r condRegion) map[string]*borderSpec {
	if len(b) == 0 {
		return nil
	}
	out := map[string]*borderSpec{}
	for _, s := range [...]struct {
		side, edge, inside string
		on                 bool
	}{
		{"top", "top", "insideH", r.top},
		{"bottom", "bottom", "insideH", r.bottom},
		{"left", "left", "insideV", r.left},
		{"right", "right", "insideV", r.right},
		{"tl2br", "tl2br", "tl2br", true},
		{"tr2bl", "tr2bl", "tr2bl", true},
	} {
		name := s.inside
		if s.on {
			name = s.edge
		}
		if v := b[name]; v != nil {
			out[s.side] = v
		}
	}
	return out
}

// boolInt returns 1 for true, 0 for false.
func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
