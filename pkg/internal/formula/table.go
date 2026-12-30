package formula

import (
	"strconv"
	"strings"

	mt "github.com/gotenberg/litho/pkg/internal/typography/mathtable"
)

// The span bounds of the HTML Standard's algorithm for processing rows
// (13.2.6 in the tables model, "colspan" clamped to 1000 and "rowspan" to
// 65534), which MathML Core, 3.5.3 applies to columnspan and rowspan.
const (
	maxColSpan = 1000
	maxRowSpan = 65534
)

// tableColumnCost is what one column of a table costs the conversion's memory
// budget while the table is laid out, a cell spanning up to 1,000 of them: the
// rows it is taken for ([columns]), its width and its offset.
const tableColumnCost = 24

// tableSpanCost is what each row a cell spans costs the budget while the table
// is laid out: the time to share its height among them, a cell spanning up to
// 65,534 rows.
const tableSpanCost = 8

// tableCell is one cell of an mtable laid out.
type tableCell struct {
	content          *box
	st               *Style
	row, col         int
	rowSpan, colSpan int
	// mtd marks a cell of an mtd element, whose own padding, border and
	// background the table draws over its whole slot; another child is
	// an anonymous cell around a box that holds its own.
	mtd bool
}

// mtable lays the table e out, styled st (MathML Core, 3.5): a CSS table
// of its mtr rows and their mtd cells, each cell's content an anonymous
// mrow centred in its column on its row's baseline, the table's middle on
// the math axis. A child of mtable that is not an mtr is a row of one
// cell, and a child of mtr that is not an mtd a cell, as CSS 2.1, 17.2.1
// wraps them in anonymous table boxes. Rows and columns have no spacing,
// border-spacing being 0 in MathML (the user agent stylesheet sets none).
func (l *layouter) mtable(e *Element, st *Style, depth int) *box {
	var cells []tableCell
	var taken columns
	rows, cols := 0, 0
	var held int64
	defer func() { l.mem.Release(held) }()
	charge := func(n int64) bool {
		if err := l.mem.Charge(n, "a formula's table"); err != nil {
			l.fail(err)
			return false
		}
		held += n
		return true
	}
	kids, index := inFlow(e)
	for ri, r := range kids {
		if !l.admit(depth + 1) {
			break
		}
		rst := l.childStyle(r, e, index[ri], st)
		rowKids, rowIndex := []*Element{r}, []int{index[ri]}
		parent, pst := e, st
		if r.Name == "mtr" {
			rowKids, rowIndex = inFlow(r)
			parent, pst = r, rst
		}
		col := 0
		for ci, ce := range rowKids {
			if !l.admit(depth + 2) {
				break
			}
			col = taken.free(int32(ri), col) //nolint:gosec // fits int32: the elements in memory are far fewer
			cst := l.childStyle(ce, parent, rowIndex[ci], pst)
			cell := tableCell{st: cst, row: ri, col: col, rowSpan: 1, colSpan: 1, mtd: ce.Name == "mtd"}
			if cell.mtd {
				cell.colSpan = spanAttr(ce, "columnspan", 1, maxColSpan)
				cell.rowSpan = spanAttr(ce, "rowspan", 0, maxRowSpan)
				cell.content = l.row(ce, cst, lctx{}, depth+2)
			} else {
				cell.content = l.layout(ce, cst, lctx{}, depth+2)
			}
			if cell.rowSpan == 0 {
				// rowspan="0" spans to the end of the row group, which
				// holds every row of the table.
				cell.rowSpan = len(kids) - ri
			}
			cell.rowSpan = max(1, min(cell.rowSpan, len(kids)-ri))
			end := col + cell.colSpan
			if room := taken.grown(end); room > taken.room() {
				if !charge(int64(room-taken.room()) * tableColumnCost) {
					return &box{}
				}
				taken.grow(room)
			}
			if cell.rowSpan > 1 && !charge(int64(cell.rowSpan)*tableSpanCost) {
				return &box{}
			}
			taken.take(col, end, int32(ri+cell.rowSpan)) //nolint:gosec // fits int32: at most the rows of the table
			col, cols = end, max(cols, end)
			cells = append(cells, cell)
		}
		rows = ri + 1
	}
	// A layout cut short has not made every row a span reaches.
	if l.err != nil {
		return &box{}
	}
	b := &box{}
	if len(cells) == 0 {
		return b
	}
	widths := make([]float64, cols)
	asc := make([]float64, rows)
	desc := make([]float64, rows)
	outer := func(c tableCell) (w, a, d float64) {
		if !c.mtd {
			return c.content.w, c.content.asc, c.content.desc
		}
		p, bd := c.st.Padding, c.st.Border
		w = p[left] + bd[left] + c.content.w + p[right] + bd[right]
		a = p[top] + bd[top] + c.content.asc
		d = c.content.desc + p[bottom] + bd[bottom]
		return w, a, d
	}
	for _, c := range cells {
		w, a, d := outer(c)
		if c.colSpan == 1 {
			widths[c.col] = max(widths[c.col], w)
		}
		asc[c.row] = max(asc[c.row], a)
		if c.rowSpan == 1 {
			desc[c.row] = max(desc[c.row], d)
		}
	}
	for i, c := range cells {
		if i%256 == 0 && l.stopped() {
			return &box{}
		}
		w, a, d := outer(c)
		if c.colSpan > 1 {
			have := 0.0
			for k := c.col; k < c.col+c.colSpan; k++ {
				have += widths[k]
			}
			if w > have {
				add := (w - have) / float64(c.colSpan)
				for k := c.col; k < c.col+c.colSpan; k++ {
					widths[k] += add
				}
			}
		}
		if c.rowSpan > 1 {
			have := asc[c.row]
			for k := c.row; k < c.row+c.rowSpan; k++ {
				have += desc[k]
				if k > c.row {
					have += asc[k]
				}
			}
			if need := a + d; need > have {
				desc[c.row+c.rowSpan-1] += need - have
			}
		}
	}
	colX := make([]float64, cols+1)
	for k, w := range widths {
		colX[k+1] = colX[k] + w
	}
	rowY := make([]float64, rows+1)
	for k := range rows {
		rowY[k+1] = rowY[k] + asc[k] + desc[k]
	}
	height := rowY[rows]
	axis := l.faceOf(st).constant(mt.AxisHeight, st.Size)
	b.w = colX[cols]
	b.asc = float64(height/2) + axis
	b.desc = float64(height/2) - axis
	b.inkAsc, b.inkDesc = b.asc, b.desc
	tableTop := -b.asc
	for ri, r := range kids[:rows] {
		if r.Name == "mtr" && r.Style != nil && !r.Style.Hidden {
			b.decorate(0, tableTop+rowY[ri], b.w, rowY[ri+1]-rowY[ri], r.Style.Background)
		}
	}
	for _, c := range cells {
		x0, w := colX[c.col], colX[c.col+c.colSpan]-colX[c.col]
		y0, h := tableTop+rowY[c.row], rowY[c.row+c.rowSpan]-rowY[c.row]
		baseline := y0 + asc[c.row]
		inner := c.content
		if c.mtd && !c.st.Hidden {
			bd := c.st.Border
			b.decorate(x0, y0, w, h, c.st.Background)
			b.decorate(x0, y0, w, bd[top], c.st.BorderColor[top])
			b.decorate(x0, y0+h-bd[bottom], w, bd[bottom], c.st.BorderColor[bottom])
			b.decorate(x0, y0, bd[left], h, c.st.BorderColor[left])
			b.decorate(x0+w-bd[right], y0, bd[right], h, c.st.BorderColor[right])
		}
		ow, _, _ := outer(c)
		x := x0 + float64((w-ow)/2)
		if c.mtd {
			x += c.st.Padding[left] + c.st.Border[left]
		}
		b.add(inner, x, baseline)
	}
	return b
}

// spanAttr reads the span attribute name of e as the HTML Standard reads
// colspan and rowspan: a non-negative integer at most limit, def for 0,
// 1 when absent or not one.
func spanAttr(e *Element, name string, def, limit int) int {
	v, ok := e.Attr(name)
	if !ok {
		return 1
	}
	v = strings.TrimSpace(v)
	end := 0
	for end < len(v) && v[end] >= '0' && v[end] <= '9' {
		end++
	}
	n, err := strconv.ParseInt(v[:end], 10, 32)
	if err != nil {
		return 1
	}
	if n == 0 {
		return def
	}
	return int(min(n, int64(limit))) // fits int: at most limit
}
