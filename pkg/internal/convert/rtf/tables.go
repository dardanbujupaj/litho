package rtf

import (
	"slices"
	"strconv"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// rowDef is a table row's definition (RTF 1.9.1, Table Definitions), its
// lengths in twips.
type rowDef struct {
	left, gap, height   int32
	leftSet             bool
	align               string
	padding             [4]int32
	padSet              [4]bool
	header, whole, auto bool
	rtl                 bool
	width, widthKind    int32
	indent              int32
	place               frame
	cells               []cellDef
	// cell is the cell whose \cellx is still to come.
	cell cellDef
}

// cellDef is a cell's definition.
type cellDef struct {
	edge             int32
	width, widthKind int32
	borders          [6]border // the last two are diagonals
	shade            shading
	padding          [4]int32
	padSet           [4]bool
	valign, flow     string
	firstV, nextV    bool
	firstH, nextH    bool
	noWrap, fit      bool
}

// cellCost is what a cell's definition costs the memory budget. A row holds
// at most 63 cells in Word (RTF 1.9.1, Table Definitions), and more here.
const cellCost = 160

// tableRow is a row read: its cells' right edges, which the table's grid is
// made of, and its element.
type tableRow struct {
	left  int32
	edges []int32
	elem  *ooxml.Element
	cells []*ooxml.Element
}

// table is a table being read.
type table struct {
	first *rowDef
	rows  []tableRow
	// row are the finished cells of the row being read, cell the blocks of
	// the open cell.
	row  [][]*ooxml.Element
	cell []*ooxml.Element
}

// level opens and closes tables until n are open, or one past the depth
// [ooxml.Package.AddTree] refuses.
func (r *reader) level(n int) {
	s := r.story
	for len(s.tables) > n {
		t := s.tables[len(s.tables)-1]
		if len(t.cell)+len(t.row) > 0 {
			// A row the source does not end.
			r.closeRow(t)
		}
		s.tables = s.tables[:len(s.tables)-1]
		if len(t.rows) > 0 {
			r.place(r.tableElem(t))
		}
	}
	for len(s.tables) < min(n, r.mem.Limits().MaxConvertDepth+1) {
		s.tables = append(s.tables, &table{})
	}
}

// endCell ends a cell: its last paragraph, and the tables in it.
func (r *reader) endCell(nested bool) {
	p := &r.group().para
	kept := *p
	p.set(inTable, true)
	if !nested {
		p.nest = 1
	} else if p.nest < 2 {
		p.nest = 2
	}
	r.endPara(false)
	*p = kept
	t := r.story.tables[len(r.story.tables)-1]
	t.row = append(t.row, t.cell)
	t.cell = nil
}

// endRow ends a row.
func (r *reader) endRow(nested bool) {
	n := 1
	if nested {
		n = max(int(r.group().para.nest), 2)
	}
	s := r.story
	if len(s.tables) < n {
		return
	}
	if s.begun && len(s.tables) == n {
		// Text after the last \cell: Word keeps it in the row.
		r.endRun()
		s.begun = false
		r.place(r.el("p", s.kids...))
		s.kids = nil
	}
	r.level(n)
	r.closeRow(s.tables[n-1])
}

// closeRow makes a row of t from the cells read and the row's definition.
func (r *reader) closeRow(t *table) {
	if len(t.cell) > 0 {
		t.row = append(t.row, t.cell)
		t.cell = nil
	}
	def := r.row
	if len(t.row) == 0 {
		return
	}
	if t.first == nil {
		first := def
		first.cells = nil // the next row's definition takes their place
		t.first = &first
	}
	row := tableRow{left: def.left, elem: r.el("tr")}
	edge := def.left
	for i := 0; r.err == nil && (i < len(t.row) || i < len(def.cells)); i++ {
		var c cellDef
		if i < len(def.cells) {
			c = def.cells[i]
		} else {
			// A cell past the definition is as wide as the last one.
			width := int32(1440)
			if n := len(row.edges); n > 1 {
				width = row.edges[n-1] - row.edges[n-2]
			}
			c.shade, c.edge = noShade, clamp32(int(edge)+int(width))
		}
		if c.edge < edge {
			c.edge = edge
		}
		edge = c.edge
		var blocks []*ooxml.Element
		if i < len(t.row) {
			blocks = t.row[i]
		}
		if len(blocks) == 0 {
			blocks = []*ooxml.Element{r.el("p")}
		}
		if n := len(row.cells); c.nextH && n > 0 {
			// Merged into the cell before it.
			row.edges[n-1] = edge
			if i < len(t.row) && holdsText(t.row[i]) {
				row.cells[n-1].Children = append(row.cells[n-1].Children, t.row[i]...)
			}
			continue
		}
		tc := r.el("tc", append([]*ooxml.Element{r.cellPr(&c)}, blocks...)...)
		row.edges = append(row.edges, edge)
		row.cells = append(row.cells, tc)
	}
	row.elem.Children = append(append(row.elem.Children, r.rowPr(&def)), row.cells...)
	t.rows = append(t.rows, row)
	t.row = nil
}

// holdsText reports whether blocks hold more than empty paragraphs.
func holdsText(blocks []*ooxml.Element) bool {
	return slices.ContainsFunc(blocks, func(e *ooxml.Element) bool {
		return e.Local != "p" || slices.ContainsFunc(e.Children, func(k *ooxml.Element) bool { return k.Local != "pPr" })
	})
}

func (r *reader) rowPr(d *rowDef) *ooxml.Element {
	pr := r.el("trPr")
	add := func(e *ooxml.Element) { pr.Children = append(pr.Children, e) }
	if d.whole {
		add(r.el("cantSplit"))
	}
	if d.height != 0 {
		rule := "atLeast"
		if d.height < 0 {
			rule = "exact"
		}
		add(r.attrs("trHeight", "val", num(max(d.height, -d.height)), "hRule", rule))
	}
	if d.header {
		add(r.el("tblHeader"))
	}
	return pr
}

// cellPr returns the w:tcPr of the cell c.
func (r *reader) cellPr(c *cellDef) *ooxml.Element {
	pr := r.el("tcPr")
	add := func(e *ooxml.Element) { pr.Children = append(pr.Children, e) }
	switch {
	case c.firstV:
		add(r.val("vMerge", "restart"))
	case c.nextV:
		add(r.val("vMerge", "continue"))
	}
	var kids []*ooxml.Element
	for side, name := range [6]string{"top", "left", "bottom", "right", "tl2br", "tr2bl"} {
		if e := r.border(name, c.borders[side]); e != nil {
			kids = append(kids, e)
		}
	}
	if len(kids) > 0 {
		add(r.el("tcBorders", kids...))
	}
	if c.shade != noShade {
		add(r.shading(c.shade))
	}
	if c.noWrap {
		add(r.el("noWrap"))
	}
	kids = nil
	for side, name := range [4]string{"top", "left", "bottom", "right"} {
		if c.padSet[side] {
			kids = append(kids, r.attrs(name, "w", num(c.padding[side]), "type", "dxa"))
		}
	}
	if len(kids) > 0 {
		add(r.el("tcMar", kids...))
	}
	if c.flow != "" {
		add(r.val("textDirection", c.flow))
	}
	if c.fit {
		add(r.el("tcFitText"))
	}
	if c.valign != "" {
		add(r.val("vAlign", c.valign))
	}
	return pr
}

// tableElem returns the w:tbl of t: its grid holds every edge of its rows'
// cells.
func (r *reader) tableElem(t *table) *ooxml.Element {
	var edges []int32
	for _, row := range t.rows {
		edges = append(edges, row.left)
		edges = append(edges, row.edges...)
	}
	slices.Sort(edges)
	edges = slices.Compact(edges)
	at := func(e int32) int { i, _ := slices.BinarySearch(edges, e); return i }
	grid := r.el("tblGrid")
	for i := 1; i < len(edges); i++ {
		grid.Children = append(grid.Children, r.attrs("gridCol", "w", num(edges[i]-edges[i-1])))
	}
	d := t.first
	tbl := r.el("tbl", r.tablePr(d, edges), grid)
	for _, row := range t.rows {
		if n := at(row.left); n > 0 {
			pr := row.elem.Children[0]
			pr.Children = append([]*ooxml.Element{
				r.val("gridBefore", strconv.Itoa(n)), r.attrs("wBefore", "w", num(row.left-edges[0]), "type", "dxa"),
			}, pr.Children...)
		}
		from := row.left
		for i, tc := range row.cells {
			to := row.edges[i]
			pr := tc.Children[0]
			own := []*ooxml.Element{r.attrs("tcW", "w", num(to-from), "type", "dxa")}
			if span := at(to) - at(from); span > 1 {
				own = append(own, r.val("gridSpan", strconv.Itoa(span)))
			}
			pr.Children = append(own, pr.Children...)
			from = to
		}
		tbl.Children = append(tbl.Children, row.elem)
	}
	return tbl
}

func (r *reader) tablePr(d *rowDef, edges []int32) *ooxml.Element {
	pr := r.el("tblPr")
	add := func(e *ooxml.Element) { pr.Children = append(pr.Children, e) }
	if f := &d.place; f.on {
		kv := []string{
			"leftFromText", num(f.hx), "rightFromText", num(f.w), "topFromText", num(f.hy), "bottomFromText", num(f.h),
			"horzAnchor", [...]string{"text", "margin", "page"}[f.hAnchor], "vertAnchor", [...]string{"margin", "text", "page"}[f.vAnchor],
		}
		if f.xAlign > 0 {
			kv = append(kv, "tblpXSpec", [...]string{"", "left", "center", "right", "inside", "outside"}[f.xAlign])
		} else {
			kv = append(kv, "tblpX", num(f.x))
		}
		if f.yAlign > 0 {
			kv = append(kv, "tblpYSpec", [...]string{"", "top", "center", "bottom", "inside", "outside", "inline"}[f.yAlign])
		} else {
			kv = append(kv, "tblpY", num(f.y))
		}
		add(r.attrs("tblpPr", kv...))
	}
	if d.rtl {
		add(r.el("bidiVisual"))
	}
	switch {
	case d.widthKind == 2 && d.width > 0:
		add(r.attrs("tblW", "w", num(d.width), "type", "pct"))
	case d.widthKind == 3 && d.width > 0:
		add(r.attrs("tblW", "w", num(d.width), "type", "dxa"))
	default:
		add(r.attrs("tblW", "w", "0", "type", "auto"))
	}
	if d.align != "" {
		add(r.val("jc", d.align))
	}
	pad := func(side int) int32 {
		if d.padSet[side] {
			return d.padding[side]
		}
		if side == left || side == right {
			return d.gap
		}
		return 0
	}
	indent := int32(0)
	if len(edges) > 0 {
		indent = edges[0]
	}
	// w:tblInd places the first cell's text before Word 2013, \trleft the
	// cell's edge.
	add(r.attrs("tblInd", "w", num(indent+pad(left)), "type", "dxa"))
	if !d.auto {
		add(r.val2("tblLayout", "type", "fixed"))
	}
	add(r.el("tblCellMar",
		r.attrs("top", "w", num(pad(top)), "type", "dxa"), r.attrs("left", "w", num(pad(left)), "type", "dxa"),
		r.attrs("bottom", "w", num(pad(bottom)), "type", "dxa"), r.attrs("right", "w", num(pad(right)), "type", "dxa")))
	return pr
}

var rowSides = map[string]int{"t": top, "l": left, "b": bottom, "r": right, "h": between, "v": bar}

// tableWord reads a control word of a row or a cell (RTF 1.9.1, Table
// Definitions).
func (r *reader) tableWord(w string, v int) bool {
	d := &r.row
	c := &d.cell
	n := clamp32(v)
	on := v != 0
	switch w {
	case "trowd":
		*d = rowDef{cells: d.cells[:0], cell: cellDef{shade: noShade}}
	case "cellx":
		c.edge = n
		if d.cells = room(r, d.cells, cellCost, "cells of a row"); r.err != nil {
			return true
		}
		d.cells = append(d.cells, *c)
		*c = cellDef{shade: noShade}
	case "trgaph":
		d.gap = max(n, 0)
	case "trleft":
		d.left, d.leftSet = n, true
	case "trrh":
		d.height = n
	case "trql", "trqc", "trqr":
		d.align = map[string]string{"trql": "left", "trqc": "center", "trqr": "right"}[w]
	case "trhdr":
		d.header = true
	case "trkeep":
		d.whole = true
	case "trautofit":
		d.auto = on
	case "rtlrow":
		d.rtl = true
	case "ltrrow":
		d.rtl = false
	case "trwWidth":
		d.width = n
	case "trftsWidth":
		d.widthKind = n
	case "tblind":
		d.indent = n
	case "trbrdrt", "trbrdrl", "trbrdrb", "trbrdrr", "trbrdrh", "trbrdrv":
		// The borders of a row are for the program that edits the table: each
		// cell states those it draws.
		r.targets = nil
	case "trpaddt", "trpaddl", "trpaddb", "trpaddr":
		side := rowSides[w[6:]]
		d.padding[side], d.padSet[side] = n, true
	case "trpaddft", "trpaddfl", "trpaddfb", "trpaddfr":
		if side := rowSides[w[7:]]; v != 3 {
			d.padSet[side] = false
		}
	case "tphmrg":
		d.place.hAnchor, d.place.on = 1, true
	case "tphpg":
		d.place.hAnchor, d.place.on = 2, true
	case "tphcol":
		d.place.hAnchor, d.place.on = 0, true
	case "tpvmrg":
		d.place.vAnchor, d.place.on = 0, true
	case "tpvpg":
		d.place.vAnchor, d.place.on = 2, true
	case "tpvpara":
		d.place.vAnchor, d.place.on = 1, true
	case "tposx", "tposnegx":
		d.place.x, d.place.on = n, true
	case "tposy", "tposnegy":
		d.place.y, d.place.on = n, true
	case "tposxl", "tposxc", "tposxr", "tposxi", "tposxo":
		d.place.xAlign, d.place.on = map[string]uint8{"l": 1, "c": 2, "r": 3, "i": 4, "o": 5}[w[5:]], true
	case "tposyt", "tposyc", "tposyb", "tposyin", "tposyoutv", "tposyil":
		d.place.yAlign, d.place.on = map[string]uint8{"t": 1, "c": 2, "b": 3, "in": 4, "outv": 5, "il": 6}[w[5:]], true
	case "tdfrmtxtLeft":
		d.place.hx = n
	case "tdfrmtxtRight":
		d.place.w = n
	case "tdfrmtxtTop":
		d.place.hy = n
	case "tdfrmtxtBottom":
		d.place.h = n
	case "clmgf":
		c.firstH = true
	case "clmrg":
		c.nextH = true
	case "clvmgf":
		c.firstV = true
	case "clvmrg":
		c.nextV = true
	case "clbrdrt", "clbrdrl", "clbrdrb", "clbrdrr":
		r.targets = []*border{&c.borders[rowSides[w[6:]]]}
	case "cldglu":
		r.targets = []*border{&c.borders[5]}
	case "cldgll":
		r.targets = []*border{&c.borders[4]}
	case "clvertalt":
		c.valign = "top"
	case "clvertalc":
		c.valign = "center"
	case "clvertalb":
		c.valign = "bottom"
	case "cltxlrtb":
		c.flow = ""
	case "cltxtbrl":
		c.flow = "tbRl"
	case "cltxbtlr":
		c.flow = "btLr"
	case "cltxlrtbv":
		c.flow = "lrTbV"
	case "cltxtbrlv":
		c.flow = "tbRlV"
	case "clcbpat":
		c.shade.back = n
	case "clcfpat":
		c.shade.fore = n
	case "clshdng":
		c.shade.pct = clamp16(v)
	case "clNoWrap":
		c.noWrap = true
	case "clFitText":
		c.fit = true
	case "clwWidth":
		c.width = n
	case "clftsWidth":
		c.widthKind = n
	case "clpadt", "clpadl", "clpadb", "clpadr":
		side := clPadSides[w[5:]]
		c.padding[side], c.padSet[side] = n, true
	case "clpadft", "clpadfl", "clpadfb", "clpadfr":
		if side := clPadSides[w[6:]]; v != 3 {
			c.padSet[side] = false
		}
	default:
		if len(w) > 4 && w[:4] == "clbg" {
			if p, ok := patternWords[w[4:]]; ok {
				c.shade.pattern = p
				return true
			}
		}
		return false
	}
	return true
}

// clPadSides are the sides \clpadt and the others set: Word writes the top
// padding as \clpadl and the left one as \clpadt.
var clPadSides = map[string]int{"t": left, "l": top, "b": bottom, "r": right}
