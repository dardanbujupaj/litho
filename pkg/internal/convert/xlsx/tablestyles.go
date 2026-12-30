package xlsx

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The sides of a differential format's border, in its element order
// (ECMA-376 Part 1, 18.8.4): the outer sides, then the inner lines.
const (
	dxfLeft = iota
	dxfRight
	dxfTop
	dxfBottom
	dxfVertical
	dxfHorizontal
)

// dxf is a differential format a table style element applies (ECMA-376
// Part 1, 18.8.14): only what it sets.
type dxf struct {
	bold, italic *bool
	// size is the font's size in points, 0 for none.
	size   float64
	color  *css.Color
	fill   *css.Color
	border [6]*sheet.Border
}

// tableStyle is a table style (ECMA-376 Part 1, 18.8.40): the format of
// each element by its type, and the stripe sizes.
type tableStyle struct {
	elements             map[string]*dxf
	rowStripe, colStripe [2]int
}

// readDxf reads a differential format (ECMA-376 Part 1, 18.8.14): its
// font's weight, slant, size and colour, its fill's colour (a solid fill's
// background colour, else its pattern colour, as LibreOffice reads a
// differential fill) and its border lines.
func (r *reader) readDxf(e *ooxml.Element) *dxf {
	d := &dxf{}
	if f := e.Child(nsMain, "font"); f != nil {
		if b := f.Child(nsMain, "b"); b != nil {
			v := ooxml.Toggle(b)
			d.bold = &v
		}
		if i := f.Child(nsMain, "i"); i != nil {
			v := ooxml.Toggle(i)
			d.italic = &v
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(attr(f.Child(nsMain, "sz"), "val")), 64); err == nil && v > 0 {
			d.size = min(v, maxFontSize)
		}
		if c, ok := r.color(f.Child(nsMain, "color")); ok {
			d.color = &c
		}
	}
	if pf := e.Child(nsMain, "fill").Child(nsMain, "patternFill"); pf != nil && attr(pf, "patternType") != "none" {
		c, ok := r.color(pf.Child(nsMain, "bgColor"))
		if !ok {
			c, ok = r.color(pf.Child(nsMain, "fgColor"))
		}
		if ok {
			d.fill = &c
		}
	}
	for _, s := range e.Child(nsMain, "border").Kids() {
		side := -1
		switch s.Local {
		case "left", "start":
			side = dxfLeft
		case "right", "end":
			side = dxfRight
		case "top":
			side = dxfTop
		case "bottom":
			side = dxfBottom
		case "vertical":
			side = dxfVertical
		case "horizontal":
			side = dxfHorizontal
		}
		if side < 0 || s.Space != nsMain {
			continue
		}
		if b := r.borderLine(s); b.Line != sheet.LineNone {
			d.border[side] = &b
		}
	}
	return d
}

// parseTableStyle reads a tableStyle element against the differential
// formats dxfs, whose ids it names from base (1 in the presets of the
// standard's annex, 0 in a workbook).
func (r *reader) parseTableStyle(ts *ooxml.Element, dxfs []*ooxml.Element, base int) *tableStyle {
	out := &tableStyle{elements: map[string]*dxf{}, rowStripe: [2]int{1, 1}, colStripe: [2]int{1, 1}}
	for _, el := range ts.Kids() {
		if !el.Is(nsMain, "tableStyleElement") {
			continue
		}
		typ := attr(el, "type")
		size := max(1, min(intAttr(el, "size", 1), 9))
		switch typ {
		case "firstRowStripe":
			out.rowStripe[0] = size
		case "secondRowStripe":
			out.rowStripe[1] = size
		case "firstColumnStripe":
			out.colStripe[0] = size
		case "secondColumnStripe":
			out.colStripe[1] = size
		}
		id := intAttr(el, "dxfId", -1) - base
		if id < 0 || id >= len(dxfs) {
			continue
		}
		out.elements[typ] = r.readDxf(dxfs[id])
	}
	return out
}

// tableStyleNamed returns the table style name: the workbook's own (its
// styles part's tableStyles), else the preset of that name, nil for none.
func (r *reader) tableStyleNamed(name string) *tableStyle {
	if ts, ok := r.styles.tables[name]; ok {
		return ts
	}
	xml, ok := presetTableStyles[name]
	if !ok {
		return nil
	}
	root, err := ooxml.Parse(r.ctx, []byte(`<s xmlns="`+nsMain+`">`+xml+`</s>`), nil)
	if err != nil {
		return nil
	}
	var ts *tableStyle
	if el := root.Child(nsMain, "tableStyles").Child(nsMain, "tableStyle"); el != nil {
		ts = r.parseTableStyle(el, root.Child(nsMain, "dxfs").Kids(), 1)
	}
	r.styles.tables[name] = ts
	return ts
}

// tableInfo is a table's area and the parts of its style it shows
// (ECMA-376 Part 1, 18.5.1.2 table, 18.5.1.5 tableStyleInfo).
type tableInfo struct {
	area                   sheet.Range
	header, total          bool
	firstCol, lastCol      bool
	rowStripes, colStripes bool
}

// maxTableCells is the empty cells a table's style reaches past which only the
// cells the sheet holds are styled, with a warning. Anti-DoS guard, not
// spec-mandated: a table made of whole columns names a million rows, and each
// empty cell styled is one more to hold and to print.
const maxTableCells = 1 << 16

// styleTable applies the table style ts to the cells of table t, over
// their own style: its fill where the cell has none, its font weight, slant,
// size and colour where the cell keeps the Normal style's, its borders where
// the cell draws none. Each attribute comes from the first element
// of the table that sets it, in LibreOffice's order: the header row's
// last and first cells, the header and total rows, the first and last
// columns, the row and column stripes outside the total row, the whole
// table.
//
// # Corpus evidence
//
//   - openxmlsdk/xlsx O12_templates: Excel prints a table's cells of the
//     Normal font at the size of the table style's format. The header row's
//     wins over the whole table's: EmployeeTimeCard_TP10192140.xltx, Normal
//     7.5, prints its header rows at 9, FamilyBudget_TP10188408.xltx its
//     headers of 9 at 6.8 points and its rows of 8 at 6.1, the page scaled.
//     A row stripe's does too: ExpenseBudget_TP10089940.xltx, Normal 11,
//     whole table 9 and stripes 8, prints 8, ShiftSchedule_TP10192013.xltx,
//     8 and 7.5, prints 7.5.
func (w *sheetReader) styleTable(ts *tableStyle, t tableInfo) {
	area := t.area
	cache := map[styleKey]*sheet.Style{}
	normal := w.r.normal()
	apply := func(cell *sheet.Cell, row, col int) {
		key := styleKey{base: w.styleAt(cell, row, col), overlay: ts.overlay(t, row, col)}
		if key.overlay == (overlay{}) {
			return
		}
		st, ok := cache[key]
		if !ok {
			st = key.apply(normal)
			cache[key] = st
		}
		cell.Style = st
	}
	w.eachAreaCell(area, apply)
}

// eachAreaCell calls apply on the cells of area in reading order, an
// empty one added, until maxTableCells cells without a style of their
// own are; past that position only on the cells the sheet holds, so the
// work follows the sheet's cells and not the area, which can name the
// whole sheet.
func (w *sheetReader) eachAreaCell(area sheet.Range, apply func(cell *sheet.Cell, row, col int)) {
	mem := limits.BudgetFrom(w.r.ctx)
	added := 0
	stopRow, stopCol := area.LastRow+1, area.FirstColumn
	// The rows the sheet lacks join it together: one inserted on its own
	// moves all those below it.
	var fresh []sheet.Row
	for row := area.FirstRow; row <= area.LastRow && stopRow > area.LastRow; row++ {
		end, unstyled := area.FirstColumn, 0
		if added < maxTableCells {
			var rw *sheet.Row
			if at, ok := w.rowAt[row]; ok {
				rw = &w.sh.Rows[at]
			} else {
				fresh = append(fresh, sheet.Row{Index: row})
				rw = &fresh[len(fresh)-1]
			}
			end, unstyled = fillCells(rw, area.FirstColumn, area.LastColumn, maxTableCells-added)
			if w.r.stop(sheet.ChargeCells(mem, unstyled)) {
				return
			}
			for i := columnIndex(rw.Cells, area.FirstColumn); i < len(rw.Cells) && rw.Cells[i].Column < end; i++ {
				apply(&rw.Cells[i], row, rw.Cells[i].Column)
			}
		}
		added += unstyled
		if end <= area.LastColumn {
			stopRow, stopCol = row, end
			w.r.warn(warn.LimitReached, warn.Approximated, fmt.Sprintf("a table of sheet %q styles more than %d empty cells; the rest of them print without its style", warn.Shown(w.sh.Name), maxTableCells))
		}
	}
	w.addRows(fresh)
	rows := w.sh.Rows
	for i := sort.Search(len(rows), func(i int) bool { return rows[i].Index >= stopRow }); i < len(rows) && rows[i].Index <= area.LastRow; i++ {
		row := rows[i].Index
		cells := rows[i].Cells
		for j := range cells {
			col := cells[j].Column
			if col < area.FirstColumn || col > area.LastColumn || row == stopRow && col < stopCol {
				continue
			}
			apply(&cells[j], row, col)
		}
	}
}

// fillCells adds the cells rw lacks from column first to last, until room of
// them have no style of their own. It returns the column it stopped at, the
// one past last when it reached it, and the cells without a style before it.
func fillCells(rw *sheet.Row, first, last, room int) (end, unstyled int) {
	from := columnIndex(rw.Cells, first)
	to, missing := from, 0
	for end = first; end <= last && unstyled < room; end++ {
		switch {
		case to == len(rw.Cells) || rw.Cells[to].Column != end:
			missing++
			unstyled++
		case rw.Cells[to].Style == nil:
			unstyled++
			to++
		default:
			to++
		}
	}
	if missing == 0 {
		return end, unstyled
	}
	cells := append(make([]sheet.Cell, 0, len(rw.Cells)+missing), rw.Cells[:from]...)
	for col := first; col < end; col++ {
		if from < to && rw.Cells[from].Column == col {
			cells = append(cells, rw.Cells[from])
			from++
		} else {
			cells = append(cells, sheet.Cell{Column: col})
		}
	}
	rw.Cells = append(cells, rw.Cells[to:]...)
	return end, unstyled
}

// addRows adds rows, sorted by their index, to those of the sheet, which has
// none of them.
func (w *sheetReader) addRows(rows []sheet.Row) {
	if len(rows) == 0 {
		return
	}
	old := w.sh.Rows
	merged := make([]sheet.Row, 0, len(old)+len(rows))
	for _, row := range rows {
		at := sort.Search(len(old), func(i int) bool { return old[i].Index > row.Index })
		merged = append(append(merged, old[:at]...), row)
		old = old[at:]
	}
	merged = append(merged, old...)
	w.sh.Rows = merged
	for i := range w.sh.Rows {
		w.rowAt[w.sh.Rows[i].Index] = i
	}
}

// overlay is what a table style gives one cell.
type overlay struct {
	bold, italic, hasBold, hasItalic bool
	// size is a font size in points, 0 for none.
	size              float64
	color, fill       css.Color
	hasColor, hasFill bool
	border            [4]sheet.Border
}

// add gives o each font and fill attribute d sets and o has not.
func (o *overlay) add(d *dxf) {
	if !o.hasBold && d.bold != nil {
		o.bold, o.hasBold = *d.bold, true
	}
	if !o.hasItalic && d.italic != nil {
		o.italic, o.hasItalic = *d.italic, true
	}
	if !o.hasColor && d.color != nil {
		o.color, o.hasColor = *d.color, true
	}
	if !o.hasFill && d.fill != nil {
		o.fill, o.hasFill = *d.fill, true
	}
	if o.size == 0 {
		o.size = d.size
	}
}

// styleKey caches the styles a table makes.
type styleKey struct {
	base    *sheet.Style
	overlay overlay
}

// apply returns the base style with the overlay, as styleTable says.
func (k styleKey) apply(normal sheet.Style) *sheet.Style {
	st := normal
	if k.base != nil {
		st = *k.base
	}
	st.Font.Families = append([]string(nil), st.Font.Families...)
	o := k.overlay
	if o.hasFill && st.Fill.Color.A == 0 {
		st.Fill.Color = o.fill
	}
	if o.hasColor && st.Font.Color == normal.Font.Color {
		st.Font.Color = o.color
	}
	if o.hasBold && st.Font.Bold == normal.Font.Bold {
		st.Font.Bold = o.bold
	}
	if o.hasItalic && st.Font.Italic == normal.Font.Italic {
		st.Font.Italic = o.italic
	}
	if o.size > 0 && st.Font.Size == normal.Font.Size {
		st.Font.Size = o.size
	}
	for i, b := range o.border {
		if b.Line != sheet.LineNone && st.Border[i].Line == sheet.LineNone {
			st.Border[i] = b
		}
	}
	return &st
}

// overlay returns what the table style gives the cell at row and col of
// table t.
func (ts *tableStyle) overlay(t tableInfo, row, col int) overlay {
	a := t.area
	header := t.header && row == a.FirstRow
	total := t.total && row == a.LastRow
	bodyRow := row - a.FirstRow
	if t.header {
		bodyRow--
	}
	var chain []*dxf
	add := func(on bool, name string) {
		if d := ts.elements[name]; on && d != nil {
			chain = append(chain, d)
		}
	}
	add(header && col == a.LastColumn, "lastHeaderCell")
	add(header && col == a.FirstColumn, "firstHeaderCell")
	add(header, "headerRow")
	add(total, "totalRow")
	add(t.firstCol && col == a.FirstColumn, "firstColumn")
	add(t.lastCol && col == a.LastColumn, "lastColumn")
	if !total && !header {
		if t.rowStripes && bodyRow >= 0 {
			first := bodyRow%(ts.rowStripe[0]+ts.rowStripe[1]) < ts.rowStripe[0]
			add(!first, "secondRowStripe")
			add(first, "firstRowStripe")
		}
		if t.colStripes {
			rel := col - a.FirstColumn
			first := rel%(ts.colStripe[0]+ts.colStripe[1]) < ts.colStripe[0]
			add(!first, "secondColumnStripe")
			add(first, "firstColumnStripe")
		}
	}
	add(true, "wholeTable")
	var o overlay
	for _, d := range chain {
		o.add(d)
	}
	// A border side comes from the first element that draws it there: an
	// element's outer side on the edge of the region it covers, its inner
	// line between two of its cells. The rows and the stripes cover the
	// table's width, the columns its height, the whole table both.
	sides := [4]struct {
		edge         bool
		outer, inner int
		vertical     bool
	}{
		css.Top:    {row == a.FirstRow, dxfTop, dxfHorizontal, false},
		css.Bottom: {row == a.LastRow, dxfBottom, dxfHorizontal, false},
		css.Left:   {col == a.FirstColumn, dxfLeft, dxfVertical, true},
		css.Right:  {col == a.LastColumn, dxfRight, dxfVertical, true},
	}
	for side, s := range sides {
		for _, d := range chain {
			region := ts.region(d)
			outer := s.edge || region == regionCell || s.vertical && region == regionColumn || !s.vertical && region == regionRow
			b := d.border[s.inner]
			if outer {
				b = d.border[s.outer]
			}
			if b != nil {
				o.border[side] = *b
				break
			}
		}
	}
	return o
}

// The regions a table style element covers.
const (
	regionTable = iota
	regionRow
	regionColumn
	regionCell
)

// region returns the region the element of format d covers: a row (the
// header and total rows, a row stripe) across the table, a column (the
// first and last columns, a column stripe) down it, one header cell, or
// the whole table.
func (ts *tableStyle) region(d *dxf) int {
	for _, e := range elementRegions {
		if ts.elements[e.name] == d {
			return e.region
		}
	}
	return regionTable
}

// elementRegions are the regions of the table style elements that cover
// less than the whole table. Each element holds its own format, so at
// most one of them matches a format.
var elementRegions = [...]struct {
	name   string
	region int
}{
	{"headerRow", regionRow},
	{"totalRow", regionRow},
	{"firstRowStripe", regionRow},
	{"secondRowStripe", regionRow},
	{"firstColumn", regionColumn},
	{"lastColumn", regionColumn},
	{"firstColumnStripe", regionColumn},
	{"secondColumnStripe", regionColumn},
	{"firstHeaderCell", regionCell},
	{"lastHeaderCell", regionCell},
}

// cellRef returns the cell at row and col, added with its row when the
// sheet lacks it.
func (w *sheetReader) cellRef(row, col int) *sheet.Cell {
	if c, ok := w.cellAt(row, col); ok {
		return c
	}
	rw := w.row(row)
	at := columnIndex(rw.Cells, col)
	rw.Cells = slices.Insert(rw.Cells, at, sheet.Cell{Column: col})
	return &rw.Cells[at]
}

// cellAt returns the cell at row and col, false when the sheet lacks it.
func (w *sheetReader) cellAt(row, col int) (*sheet.Cell, bool) {
	at, ok := w.rowAt[row]
	if !ok {
		return nil, false
	}
	cells := w.sh.Rows[at].Cells
	if i := columnIndex(cells, col); i < len(cells) && cells[i].Column == col {
		return &cells[i], true
	}
	return nil, false
}

// columnIndex returns the index of the first of cells, sorted by column
// as [sheetReader.sheetData] leaves them, at or past column col.
func columnIndex(cells []sheet.Cell, col int) int {
	return sort.Search(len(cells), func(i int) bool { return cells[i].Column >= col })
}

// styleAt returns the style the cell draws with: its own, else its row's,
// else its column's, nil for the default.
func (w *sheetReader) styleAt(c *sheet.Cell, row, col int) *sheet.Style {
	if c.Style != nil {
		return c.Style
	}
	if at, ok := w.rowAt[row]; ok && w.sh.Rows[at].Style != nil {
		return w.sh.Rows[at].Style
	}
	return w.columnStyle(col)
}

// columnStyle returns the style of the column col, nil for none.
func (w *sheetReader) columnStyle(col int) *sheet.Style {
	cols := w.sh.Columns
	if i := sort.Search(len(cols), func(i int) bool { return cols[i].Last >= col }); i < len(cols) && cols[i].First <= col {
		return cols[i].Style
	}
	return nil
}
