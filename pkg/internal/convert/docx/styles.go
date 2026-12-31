package docx

import (
	"maps"
	"slices"
	"strings"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// style is one w:style definition (ECMA-376 Part 1, 17.7.4.17).
type style struct {
	id, typ, name, basedOn, link string
	isDefault                    bool
	ppr                          *paraProps
	rpr                          *runProps
	tbl                          *tableProps
	tc                           *cellProps
	tr                           *rowProps
	// cond holds the conditional formatting of a table style by type
	// (17.7.6: wholeTable, firstRow, band1Horz...).
	cond map[string]*condFormat
}

// condFormat is one w:tblStylePr (ECMA-376 Part 1, 17.7.6.6).
type condFormat struct {
	ppr *paraProps
	rpr *runProps
	tbl *tableProps
	tc  *cellProps
	tr  *rowProps
}

// unstatedKern is the least font size in points that kerns in a document
// that states no default run properties: ECMA-376 Part 1, 17.7.5.5 leaves
// them to the application, and Word and LibreOffice both kern every size
// there, where a stated w:rPrDefault without w:kern kerns none (17.3.2.19).
// Half a point is the least size w:sz can say.
const unstatedKern = 0.5

// unstatedAfter and unstatedLine are the paragraph spacing of a document
// that states no default paragraph properties (no w:pPrDefault, 17.7.5.3,
// which leaves them to the application), as Word prints it: 8 points
// after each paragraph and lines 1.15 times their height, 276 240ths.
//
// # Corpus evidence
//
//   - probe, docx: three paragraphs without a styles part, and with a
//     styles part without docDefaults, print in Calibri 12 25.0 points
//     apart from one line to the next paragraph and their wrapped lines
//     about 16.9 points apart, 1.15 times Calibri's 14.65.
//   - probe, docx: a document whose docDefaults hold an rPrDefault alone,
//     on a grid of 15.6-point lines, spaces its single-line paragraphs
//     1.15 pitches apart plus 8 points.
//   - poi/docx document/Bug66263-paragraph.docx and libreoffice/docx
//     ooxmlexport/customxml-two-data-stores.docx, with no styles part:
//     single-line paragraphs 25.0 points apart.
const (
	unstatedAfter float64 = 8
	unstatedLine  float64 = 276
)

// styleSheet is the resolved styles part (ECMA-376 Part 1, 17.7).
type styleSheet struct {
	byID map[string]*style
	// defRun and defPara are the document defaults (17.7.5).
	defRun  runProps
	defPara paraProps
	// defaultPara, defaultChar and defaultTable are the default styles of
	// each type (17.7.4.17, the default attribute).
	defaultPara, defaultChar, defaultTable string
	// absent reports a document without a styles part, and runDefaults
	// one whose document defaults state run properties (rPrDefault);
	// eastAsianDefaults one whose run defaults name an East Asian face
	// (rFonts eastAsia, not through the theme).
	absent, runDefaults, eastAsianDefaults bool
	// headings holds the paragraph style named "heading n" at n, for the
	// headings of imported HTML, found once a set of styles; nil until
	// asked, and again once styles are added.
	headings []string
	// merged holds the properties of the paragraph and character styles
	// merged along their chains, by id, charged to mem; nil until one is
	// asked for, and again once styles are added.
	merged map[string]*mergedStyle
	// named holds the ids [styleSheet.styleByName] found; nil until one is
	// asked for, and again once styles are added.
	named map[styleName]string
	mem   *limits.Budget
}

// styleName is the name and the type a style is looked up by.
type styleName struct{ name, typ string }

// mergedStyle is the properties of a style merged along its chain.
type mergedStyle struct {
	ppr paraProps
	// base and own are ppr in two parts when a style of the chain states a
	// numbering (17.3.1.19 numPr): what the styles before it state, then what
	// it and those after it do. The numbering's paragraph properties lay
	// between them ([document.resolvePara]). Both are nil otherwise.
	base, own *paraProps
	rpr       runProps
	// table is what a table style has besides, nil for one of another type.
	table *mergedTable
	// cycle marks a style whose chain comes back to a style in it, and so
	// reads another way from each of them: what is merged is its alone.
	cycle bool
}

// mergedTable is the table and cell properties of a table style, and its
// conditional formats by their type (17.7.6), read and never written.
type mergedTable struct {
	tbl  tableProps
	tc   cellProps
	cond map[string]*condFormat
}

// merge returns t with the properties of the style st laid over it.
func (t *mergedTable) merge(st *style) *mergedTable {
	if st.typ != "table" {
		return nil
	}
	if t == nil {
		t = &mergedTable{}
	}
	out := &mergedTable{tbl: t.tbl.merge(st.tbl), tc: t.tc.merge(st.tc), cond: t.cond}
	if len(st.cond) > 0 {
		out.cond = maps.Clone(t.cond)
		if out.cond == nil {
			out.cond = map[string]*condFormat{}
		}
		maps.Copy(out.cond, st.cond)
	}
	return out
}

// styleCost and mergedStyleCost are what a style and its merged properties
// hold of the conversion's memory budget.
const (
	styleCost       = 2 << 10
	mergedStyleCost = int64(unsafe.Sizeof(mergedStyle{})) + 128
	// mergedTableCost covers the map of the formats, a dozen at most.
	mergedTableCost = int64(unsafe.Sizeof(mergedTable{})) + 1<<10
)

// add records st, reporting false when a style of its id is there already.
func (s *styleSheet) add(st *style) bool {
	if _, dup := s.byID[st.id]; dup {
		return false
	}
	s.byID[st.id] = st
	s.headings, s.merged, s.named = nil, nil, nil
	return true
}

// merge returns the properties of the style id merged along its basedOn chain,
// from its root down, a style of another type, a missing one or one already in
// the chain ending it. Each style of a chain is merged once however many styles
// and paragraphs use it.
func (s *styleSheet) merge(id string) *mergedStyle {
	first, ok := s.byID[id]
	if !ok {
		return &mergedStyle{}
	}
	if m := s.merged[id]; m != nil {
		return m
	}
	if s.merged == nil {
		s.merged = map[string]*mergedStyle{}
	}
	m, cycle := &mergedStyle{}, false
	var chain []*style
	seen := map[*style]bool{}
	for st := first; st != nil && st.typ == first.typ; st = s.byID[st.basedOn] {
		if known := s.merged[st.id]; known != nil && !known.cycle {
			m = known
			break
		}
		if seen[st] {
			cycle = true
			break
		}
		seen[st] = true
		chain = append(chain, st)
	}
	for _, st := range slices.Backward(chain) {
		cost := mergedStyleCost
		if st.typ == "table" {
			cost += mergedTableCost
		}
		if n := len(st.ppr.stops()); n > 0 {
			// The merged style has a list of its own; one that states no
			// stop shares its parent's.
			cost += int64(len(m.ppr.tabs)+n) * int64(unsafe.Sizeof(tabSpec{}))
		}
		base, own := m.base, m.own
		later := own != nil && st.ppr != nil
		if p := st.ppr; p != nil && (p.numID != nil || p.ilvl != nil) {
			base, own, later = &m.ppr, p, false
		}
		if later {
			cost += int64(unsafe.Sizeof(paraProps{})) + int64(len(own.tabs)+len(st.ppr.tabs))*int64(unsafe.Sizeof(tabSpec{}))
		}
		if s.mem.Charge(cost, "styles") != nil {
			break // the refusal ends the conversion
		}
		if later {
			own = new(own.merge(st.ppr))
		}
		m = &mergedStyle{ppr: m.ppr.merge(st.ppr), base: base, own: own, rpr: m.rpr.merge(st.rpr), table: m.table.merge(st), cycle: cycle}
		if !cycle || st == first {
			s.merged[st.id] = m
		}
	}
	return m
}

// paragraphStyleNamed returns the id of the paragraph style named name,
// case ignored, the least id of several, "" for none.
func (s *styleSheet) paragraphStyleNamed(name string) string {
	return s.styleByName(name, "paragraph")
}

// headingStyle returns the id of the paragraph style named "heading n",
// n 1 to 6, the least id of several, "" for none. One pass over the
// styles finds all six: a chunk's every heading asking would cost the
// headings times the styles.
func (s *styleSheet) headingStyle(n int) string {
	if s.headings == nil {
		s.headings = make([]string, 7)
		for id, st := range s.byID {
			if st.typ != "paragraph" || len(st.name) != len("heading 1") || !strings.EqualFold(st.name[:len("heading ")], "heading ") {
				continue
			}
			k := int(st.name[len(st.name)-1] - '0')
			if k >= 1 && k <= 6 && (s.headings[k] == "" || id < s.headings[k]) {
				s.headings[k] = id
			}
		}
	}
	if n < 1 || n > 6 {
		return ""
	}
	return s.headings[n]
}

// parseStyles reads the styles part's root, w:styles; nil yields the
// built-in defaults alone.
//
// A document that states no default run properties, no styles part, no
// docDefaults or no w:rPrDefault in it, prints in Calibri 12 as Word
// prints it: ECMA-376 Part 1, 17.7.5.5 leaves those defaults to the
// application.
//
// # Corpus evidence
//
//   - libreoffice/docx: ooxmlimport/tdf108350.docx, tdf108714.docx,
//     tdf108806.docx, tdf108849.docx, layout/tdf117188.docx,
//     ooxmlimport/linked-picture.docx and
//     ooxmlexport/customxml-two-data-stores.docx, which have no styles
//     part, print their unstyled runs in Calibri 12; so do
//     ooxmlimport/tdf104167.docx and ooxmlexport/fdo59273.docx, whose
//     styles part has no docDefaults.
//   - poi/docx: document/Bug60341.docx, Bug66263-paragraph.docx,
//     Bug66263-table.docx and openxml4j/TestCreatePackageOUTPUT.docx, with
//     no styles part, the same.
//   - libreoffice/docx ooxmlexport/NumberedList.docx: an rPrDefault naming
//     a font and no size prints at 10 points, the size of 17.3.2.38.
//   - probe, docx: a 24 pt line of Calibri, with and without w:kern, in
//     six documents: no styles part, a styles part without docDefaults, an
//     empty docDefaults, docDefaults with pPrDefault alone, an empty
//     rPrDefault, and an rPrDefault that names fonts and a size. Word and
//     LibreOffice kern the line without w:kern in the first four and leave
//     it unkerned in the last two. At 6 pt, without a styles part, both
//     kern it too.
//   - poi/docx 60329: its spacer rows of trHeight 180 twips hold an empty
//     paragraph of EmptyCellLayoutStyle, a style of 1 point text with a
//     name and neither styleId nor type; Word prints the rows 9.8 points
//     apart from the rows before them where a row of Normal text would
//     take 12.4.
func (d *document) parseStyles(root *ooxml.Element) *styleSheet {
	s := &styleSheet{byID: map[string]*style{}, mem: d.mem}
	if root == nil || root.Child(w, "docDefaults").Child(w, "rPrDefault") == nil {
		s.defRun.fonts = fontSpec{ascii: "Calibri", hAnsi: "Calibri"}
		s.defRun.size = new(12.0)
		s.defRun.sizeCs = new(12.0)
		s.defRun.kern = new(unstatedKern)
	}
	if root == nil || root.Child(w, "docDefaults").Child(w, "pPrDefault") == nil {
		s.defPara.after = new(unstatedAfter)
		s.defPara.line = new(unstatedLine)
		s.defPara.lineRule = new("auto")
	}
	if root == nil {
		s.absent = true
		d.setCharUnit(s.defRun.size)
		return s
	}
	dd := root.Child(w, "docDefaults")
	if dd != nil {
		if rd := dd.Child(w, "rPrDefault"); rd != nil {
			s.runDefaults = true
			if r := rd.Child(w, "rPr"); r != nil {
				s.defRun = *d.parseRunProps(r)
				_, s.eastAsianDefaults = r.Child(w, "rFonts").Attr("eastAsia")
			}
		}
	}
	d.setCharUnit(s.defRun.size)
	if dd != nil {
		if p := dd.Child(w, "pPrDefault").Child(w, "pPr"); p != nil {
			s.defPara = *d.parseParaProps(p)
		}
	}
	for _, e := range root.Kids() {
		if !e.Is(w, "style") {
			continue
		}
		if !d.take(1+len(e.Kids()), styleCost, "styles") {
			return s
		}
		st := &style{
			id:        attrOr(e, "styleId"),
			typ:       attrOr(e, "type"),
			name:      attrOr(e.Child(w, "name"), "val"),
			basedOn:   attrOr(e.Child(w, "basedOn"), "val"),
			link:      attrOr(e.Child(w, "link"), "val"),
			isDefault: hasAttr(e, "default") && ooxml.OnOff(attrOr(e, "default"), true),
		}
		if st.typ == "" {
			st.typ = "paragraph"
		}
		if p := e.Child(w, "pPr"); p != nil {
			st.ppr = d.parseParaProps(p)
		}
		if lvl, ok := builtinHeading(st); ok && (st.ppr == nil || st.ppr.outline == nil) {
			if st.ppr == nil {
				st.ppr = &paraProps{}
			}
			st.ppr.outline = new(lvl)
		}
		if r := e.Child(w, "rPr"); r != nil {
			st.rpr = d.parseRunProps(r)
		}
		if t := e.Child(w, "tblPr"); t != nil {
			st.tbl = d.parseTableProps(t)
		}
		if t := e.Child(w, "tcPr"); t != nil {
			st.tc = d.parseCellProps(t)
		}
		if t := e.Child(w, "trPr"); t != nil {
			st.tr = parseRowProps(t)
		}
		for _, c := range e.Kids() {
			if !c.Is(w, "tblStylePr") {
				continue
			}
			if st.cond == nil {
				st.cond = map[string]*condFormat{}
			}
			typ := attrOr(c, "type")
			if !slices.Contains(condOrder[:], typ) {
				continue // of no cell (17.18.89 ST_TblStyleOverrideType)
			}
			cf := &condFormat{}
			if p := c.Child(w, "pPr"); p != nil {
				cf.ppr = d.parseParaProps(p)
			}
			if r := c.Child(w, "rPr"); r != nil {
				cf.rpr = d.parseRunProps(r)
			}
			if t := c.Child(w, "tblPr"); t != nil {
				cf.tbl = d.parseTableProps(t)
			}
			if t := c.Child(w, "tcPr"); t != nil {
				cf.tc = d.parseCellProps(t)
			}
			if t := c.Child(w, "trPr"); t != nil {
				cf.tr = parseRowProps(t)
			}
			st.cond[typ] = cf
		}
		if st.id == "" {
			// Word keys a style without a styleId by its name: a pStyle
			// naming it applies it.
			st.id = st.name
		}
		if st.id == "" {
			continue
		}
		if !s.add(st) {
			// The first definition of an ID wins, as Word reads it.
			continue
		}
		if st.isDefault {
			switch st.typ {
			case "paragraph":
				// The last default paragraph style wins (17.7.4.17: "If
				// this attribute is specified by multiple styles, then the
				// last instance shall be used"), as LibreOffice reads it.
				s.defaultPara = st.id
			case "character":
				if s.defaultChar == "" {
					s.defaultChar = st.id
				}
			case "table":
				if s.defaultTable == "" {
					s.defaultTable = st.id
				}
			}
		}
	}
	return s
}

// hasAttr reports whether e carries the attribute local.
func hasAttr(e *ooxml.Element, local string) bool {
	_, ok := e.Attr(local)
	return ok
}

// paraStyle returns the paragraph properties of paragraph style id merged
// along its chain; an unknown id takes the default paragraph style
// (17.7.4.17).
func (s *styleSheet) paraStyle(id string) paraProps {
	return s.mergedPara(id).ppr
}

// mergedPara returns the paragraph style id merged along its chain, as
// [styleSheet.paraStyle] finds it.
func (s *styleSheet) mergedPara(id string) *mergedStyle {
	if _, ok := s.byID[id]; !ok || s.byID[id].typ != "paragraph" {
		id = s.defaultPara
	}
	if st, ok := s.byID[id]; !ok || st.typ != "paragraph" {
		return &mergedStyle{}
	}
	return s.merge(id)
}

// isHyperlink reports the character style Word links take, the one
// whose ID or name is Hyperlink.
func (s *styleSheet) isHyperlink(id string) bool {
	st, ok := s.byID[id]
	return ok && st.typ == "character" && (strings.EqualFold(st.id, "Hyperlink") || strings.EqualFold(st.name, "Hyperlink"))
}

// charStyle returns the run properties of character style id merged along
// its chain, none for an unknown id.
func (s *styleSheet) charStyle(id string) runProps {
	if st, ok := s.byID[id]; !ok || st.typ != "character" {
		return runProps{}
	}
	return s.merge(id).rpr
}

// styleByName returns the ID of the style of type typ whose name is name,
// compared without case, "" for none: the first in ID order. Each name is
// looked for once, however many pages or entries ask for it.
func (s *styleSheet) styleByName(name, typ string) string {
	key := styleName{name, typ}
	if id, ok := s.named[key]; ok {
		return id
	}
	best := ""
	for id, st := range s.byID {
		if st.typ == typ && strings.EqualFold(st.name, name) && (best == "" || id < best) {
			best = id
		}
	}
	if s.named == nil {
		s.named = map[styleName]string{}
	}
	s.named[key] = best
	return best
}

// tableStyle returns the table style id merged along its chain, the default
// table style for an unknown id.
func (s *styleSheet) tableStyle(id string) *mergedStyle {
	if st, ok := s.byID[id]; !ok || st.typ != "table" {
		id = s.defaultTable
	}
	m := &mergedStyle{}
	if st, ok := s.byID[id]; ok && st.typ == "table" {
		m = s.merge(id)
	}
	if m.table == nil {
		return &mergedStyle{ppr: m.ppr, rpr: m.rpr, table: &mergedTable{}}
	}
	return m
}

// builtinHeading returns the outline level of a built-in heading style,
// the paragraph style named "heading 1" to "heading 9" (ECMA-376 Part 1,
// 17.7.4.9 name: the built-in styles are named by their English names),
// 0 to 8: Word gives such a style its outline level when the style does
// not set one (17.3.1.20 outlineLvl).
//
// # Corpus evidence
//
//   - poi/docx document/61787: Word bookmarks the paragraphs of heading
//     styles whose definitions carry no w:outlineLvl, at the level their
//     names say.
//   - libreoffice/docx ooxmlimport/tdf104167: the same.
func builtinHeading(st *style) (int, bool) {
	if st.typ != "paragraph" {
		return 0, false
	}
	n, ok := strings.CutPrefix(strings.ToLower(st.name), "heading ")
	if !ok || len(n) != 1 || n[0] < '1' || n[0] > '9' {
		return 0, false
	}
	return int(n[0] - '1'), true
}
