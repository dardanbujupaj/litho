package rtf

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/rtf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// mainPart is the name of the document's main part.
const mainPart = "word/document.xml"

// docProps are the document properties the reader keeps (RTF 1.9.1,
// Document Formatting Properties), lengths in twips. Sections take the page
// setup they do not state from here.
type docProps struct {
	width, height                    int32
	margins                          [4]int32
	gutter                           int32
	landscape, facing, mirror        bool
	gutterTop, widow, sectionEndnote bool
	// pageNotes says that footnotes print on their page.
	pageNotes             bool
	tab                   int32
	pageStart             int32
	noteFormat, noteStart [2]string
	noteRestart           [2]string
	compat                []string
	// modern holds the words of [oldLayout] the source states.
	modern map[string]bool
	// collapse prints the larger of the spaces between two paragraphs, as
	// HTML does, not their sum (\htmautsp).
	collapse bool
	// keepMark keeps a paragraph's mark before the page break that ends it
	// (\spltpgpar).
	keepMark bool
}

// defaultDoc is the page setup of a source that states none. The
// specification gives 1800 for the left and right margins (RTF 1.9.1,
// Document Formatting Properties); Word for the web draws 1440.
var defaultDoc = docProps{width: 12240, height: 15840, margins: [4]int32{top: 1440, left: 1440, bottom: 1440, right: 1440}, tab: 720}

// unset marks a length of a section the source does not state.
const unset = int32(-1 << 31)

// sectProps are the properties of a section (RTF 1.9.1, Section Formatting
// Properties).
type sectProps struct {
	width, height          int32
	margins                [4]int32
	gutter, header, footer int32
	landscape, title       bool
	breakKind              string
	columns, columnGap     int32
	columnWidths           [][2]int32
	column                 int
	line                   bool
	pageFormat             string
	pageStart              int32
	restart                bool
	valign, flow           string
	rtl                    bool
	lineStep, lineGap      int32
	lineStart              int32
	lineRestart            string
	grid                   string
	gridLine, gridChar     int32
	borders                [4]border
	borderOffset           int32
	noteFormat, noteStart  [2]string
	noteRestart            [2]string
	// refs are the header and footer references of the section, which
	// outlive its \sectd.
	refs []*ooxml.Element
}

func defaultSection() sectProps {
	return sectProps{
		width: unset, height: unset, margins: [4]int32{unset, unset, unset, unset}, gutter: unset, header: 720, footer: 720,
		breakKind: "nextPage", columns: 1, columnGap: 720, pageStart: 1, lineStart: 1,
	}
}

func or(v, def int32) int32 {
	if v == unset {
		return def
	}
	return v
}

// noteFormats are the endings of the number format words of notes, after
// "ftnn", "aftnn", "sftnn" and "saftnn".
var noteFormats = map[string]string{
	"ar": "decimal", "alc": "lowerLetter", "auc": "upperLetter", "rlc": "lowerRoman", "ruc": "upperRoman", "chi": "chicago",
	"chosung": "chosung", "cnum": "decimalEnclosedCircle", "dbar": "decimalFullWidth", "dbnum": "japaneseCounting", "dbnumd": "japaneseDigitalTenThousand",
	"dbnumt": "japaneseLegal", "dbnumk": "chineseCountingThousand", "ganada": "ganada", "zodiac": "ideographZodiac",
}

// pageFormats are the endings of the page number format words, after "pgn".
var pageFormats = map[string]string{
	"dec": "decimal", "ucrm": "upperRoman", "lcrm": "lowerRoman", "ucltr": "upperLetter", "lcltr": "lowerLetter", "bidia": "arabicAlpha", "bidib": "arabicAbjad",
	"chosung": "chosung", "cnum": "decimalEnclosedCircle", "dbnum": "japaneseCounting", "dbnumd": "japaneseDigitalTenThousand", "dbnumt": "japaneseLegal",
	"dbnumk": "chineseCountingThousand", "decd": "decimalFullWidth", "ganada": "ganada", "gbnum": "decimalEnclosedFullstop", "gbnumd": "decimalEnclosedParen",
	"hindia": "hindiVowels", "hindib": "hindiConsonants", "hindic": "hindiNumbers", "hindid": "hindiCounting", "id": "numberInDash",
	"thaia": "thaiLetters", "thaib": "thaiNumbers", "thaic": "thaiCounting", "vieta": "vietnameseCounting", "zodiac": "ideographZodiac",
}

// pageSide returns n, the width or height of a page in twips, or def where
// Word accepts no such page: it takes 0.1 to 22 inches.
func pageSide(n, def int32) int32 {
	if n < 144 || n > 31680 {
		return def
	}
	return n
}

// sectWord reads a control word of a section.
func (r *reader) sectWord(w string, v int) bool {
	s := &r.sect
	n := clamp32(v)
	switch w {
	case "sectd":
		refs := s.refs
		*s = defaultSection()
		s.refs = refs
	case "pgwsxn":
		s.width = pageSide(n, unset)
	case "pghsxn":
		s.height = pageSide(n, unset)
	case "margtsxn":
		s.margins[top] = n
	case "marglsxn":
		s.margins[left] = n
	case "margbsxn":
		s.margins[bottom] = n
	case "margrsxn":
		s.margins[right] = n
	case "guttersxn":
		s.gutter = n
	case "headery":
		s.header = n
	case "footery":
		s.footer = n
	case "lndscpsxn":
		s.landscape = true
	case "titlepg":
		s.title = true
	case "sbknone", "sbkcol", "sbkpage", "sbkeven", "sbkodd":
		s.breakKind = map[string]string{"sbknone": "continuous", "sbkcol": "nextColumn", "sbkpage": "nextPage", "sbkeven": "evenPage", "sbkodd": "oddPage"}[w]
	case "cols":
		s.columns = max(1, min(n, maxColumns))
	case "colsx":
		s.columnGap = max(n, 0)
	case "colno":
		s.column = max(1, min(v, maxColumns)) - 1
		for len(s.columnWidths) <= s.column {
			s.columnWidths = append(s.columnWidths, [2]int32{})
		}
	case "colw", "colsr":
		if s.column < len(s.columnWidths) {
			s.columnWidths[s.column][map[string]int{"colw": 0, "colsr": 1}[w]] = max(n, 0)
		}
	case "linebetcol":
		s.line = true
	case "pgnstarts":
		s.pageStart = n
	case "pgnrestart":
		s.restart = true
	case "pgncont":
		s.restart = false
	case "vertal", "vertalb":
		s.valign = "bottom"
	case "vertalt":
		s.valign = "top"
	case "vertalc":
		s.valign = "center"
	case "vertalj":
		s.valign = "both"
	case "stextflow":
		s.flow = [...]string{"", "tbRl", "btLr", "tbRlV", "lrTbV", "tbRl"}[max(0, min(v, 5))]
	case "rtlsect":
		s.rtl = true
	case "ltrsect":
		s.rtl = false
	case "sftnbj", "sftntj":
		r.doc.pageNotes = true
	case "linemod":
		s.lineStep = max(n, 0)
	case "linex":
		s.lineGap = n
	case "linestarts":
		s.lineStart = n
	case "linerestart":
		s.lineRestart = "newSection"
	case "lineppage":
		s.lineRestart = "newPage"
	case "linecont":
		s.lineRestart = "continuous"
	case "sectlinegrid":
		s.gridLine = n
	case "sectexpand":
		s.gridChar = n
	case "sectdefaultcl":
		s.grid = ""
	case "sectspecifyl":
		s.grid = "lines"
	case "sectspecifycl":
		s.grid = "linesAndChars"
	case "sectspecifygen", "sectspecifygenN":
		s.grid = "snapToChars"
	case "pgbrdrt":
		r.targets = []*border{&s.borders[top]}
	case "pgbrdrl":
		r.targets = []*border{&s.borders[left]}
	case "pgbrdrb":
		r.targets = []*border{&s.borders[bottom]}
	case "pgbrdrr":
		r.targets = []*border{&s.borders[right]}
	case "pgbrdropt":
		s.borderOffset = n
	default:
		if rest, ok := strings.CutPrefix(w, "pgn"); ok {
			if f, ok := pageFormats[rest]; ok {
				s.pageFormat = f
				return true
			}
		}
		if strings.HasPrefix(w, "s") {
			return noteWord(w[1:], v, &s.noteFormat, &s.noteStart, &s.noteRestart)
		}
		return false
	}
	return true
}

// maxColumns is the most columns of a section (Word's own bound).
const maxColumns = 45

// noteWord reads a control word of the numbering of footnotes, "ftn", or
// endnotes, "aftn".
func noteWord(w string, v int, format, start, restart *[2]string) bool {
	i := 0
	rest, ok := strings.CutPrefix(w, "ftn")
	if !ok {
		if rest, ok = strings.CutPrefix(w, "aftn"); !ok {
			return false
		}
		i = 1
	}
	switch rest {
	case "start":
		start[i] = num(max(clamp32(v), 0))
	case "rstcont":
		restart[i] = "continuous"
	case "restart":
		restart[i] = "eachSect"
	case "rstpg":
		restart[i] = "eachPage"
	default:
		if rest == "" || rest[0] != 'n' {
			return false
		}
		f, ok := noteFormats[rest[1:]]
		if ok {
			format[i] = f
		}
		return ok
	}
	return true
}

// docWord reads a control word of the document.
func (r *reader) docWord(w string, v int, on bool) bool {
	d := &r.doc
	n := clamp32(v)
	switch w {
	case "ansicpg":
		if c := rtf.CodepageCharset(v); c != "" {
			r.charset = c
		}
	case "mac":
		r.charset = "macintosh"
	case "pc":
		r.charset = "cp437"
	case "pca":
		r.charset = "cp850"
	case "deff", "stshfloch", "stshfhich", "stshfdbch", "adeff", "stshfbi":
		switch w {
		case "deff":
			r.defFont[fontASCII], r.defFont[fontHAnsi] = n, n
			r.group().font = n
		case "stshfdbch":
			r.defFont[fontEastAsia] = n
		case "adeff", "stshfbi":
			r.defFont[fontCS] = n
		}
		r.group().char.fonts = r.defFont
	case "deflang", "deflangfe", "adeflang":
		r.defLang[map[string]int{"deflang": 0, "deflangfe": 1, "adeflang": 2}[w]] = n
		r.group().char.lang = r.defLang
	case "paperw":
		d.width = pageSide(n, d.width)
	case "paperh":
		d.height = pageSide(n, d.height)
	case "margt":
		d.margins[top] = n
	case "margl":
		d.margins[left] = n
	case "margb":
		d.margins[bottom] = n
	case "margr":
		d.margins[right] = n
	case "gutter":
		d.gutter = n
	case "landscape":
		d.landscape = true
	case "facingp":
		d.facing = on
	case "margmirror":
		d.mirror = on
	case "gutterprl":
		d.gutterTop = true
	case "deftab":
		d.tab = n
	case "widowctrl":
		d.widow = true
		r.group().para.set(widow, true)
	case "pgnstart":
		d.pageStart = n
	case "aendnotes":
		d.sectionEndnote = true
	case "nolead":
		d.compat = append(d.compat, "noLeading")
	case "nocolbal":
		d.compat = append(d.compat, "noColumnBalance")
	case "spltpgpar":
		d.keepMark = true
	case "wraptrsp":
		d.compat = append(d.compat, "wrapTrailSpaces")
	case "htmautsp":
		d.collapse = true
	case "noultrlspc", "dntblnsbdb", "nospaceforul", "expshrtn":
		if d.modern == nil {
			d.modern = map[string]bool{}
		}
		d.modern[w] = true
	case "ftnbj", "ftntj":
		d.pageNotes = true
	default:
		return noteWord(w, v, &d.noteFormat, &d.noteStart, &d.noteRestart)
	}
	return true
}

// endSection ends the section at the open paragraph.
func (r *reader) endSection() {
	if r.story.kind != bodyStory {
		return
	}
	r.group().para.set(inTable, false)
	r.endPara(true)
	r.sect.refs = nil
}

// sectPr returns the w:sectPr of the section that ends.
func (r *reader) sectPr() *ooxml.Element {
	s, d := &r.sect, &r.doc
	pr := r.el("sectPr", s.refs...)
	add := func(e *ooxml.Element) { pr.Children = append(pr.Children, e) }
	for i, name := range [2]string{"footnotePr", "endnotePr"} {
		var kids []*ooxml.Element
		for _, p := range [...]struct{ local, own, doc string }{
			{"numFmt", s.noteFormat[i], d.noteFormat[i]}, {"numStart", s.noteStart[i], d.noteStart[i]}, {"numRestart", s.noteRestart[i], d.noteRestart[i]},
		} {
			if v := p.own; v != "" {
				kids = append(kids, r.val(p.local, v))
			} else if p.doc != "" {
				kids = append(kids, r.val(p.local, p.doc))
			}
		}
		if len(kids) > 0 {
			add(r.el(name, kids...))
		}
	}
	add(r.val("type", s.breakKind))
	size := r.attrs("pgSz", "w", num(or(s.width, d.width)), "h", num(or(s.height, d.height)))
	if s.landscape || s.width == unset && d.landscape {
		size.Attrs = append(size.Attrs, attr("orient", "landscape"))
	}
	add(size)
	// A top or bottom margin under zero states an exact distance, as in a
	// DOCX file.
	m := func(side int) string { return num(or(s.margins[side], d.margins[side])) }
	across := func(side int) string { return num(max(or(s.margins[side], d.margins[side]), 0)) }
	add(r.attrs("pgMar", "top", m(top), "right", across(right), "bottom", m(bottom), "left", across(left),
		"header", num(s.header), "footer", num(s.footer), "gutter", num(max(or(s.gutter, d.gutter), 0))))
	var kids []*ooxml.Element
	for i, b := range s.borders {
		if e := r.border(sideNames[i], b); e != nil {
			kids = append(kids, e)
		}
	}
	if len(kids) > 0 {
		e := r.el("pgBorders", kids...)
		// \pgbrdropt: the pages in its low three bits, a border behind the
		// text at 8, one measured from the page's edge at 32.
		from := "text"
		if s.borderOffset&32 != 0 {
			from = "page"
		}
		add(setAttrs(e, "display", [...]string{"allPages", "firstPage", "notFirstPage", "allPages"}[s.borderOffset&3], "offsetFrom", from))
	}
	if s.lineStep > 0 {
		e := r.attrs("lnNumType", "countBy", num(s.lineStep), "start", num(max(s.lineStart-1, 0)))
		if s.lineGap > 0 {
			e.Attrs = append(e.Attrs, attr("distance", num(s.lineGap)))
		}
		if s.lineRestart != "" {
			e.Attrs = append(e.Attrs, attr("restart", s.lineRestart))
		}
		add(e)
	}
	if s.pageFormat != "" || s.restart {
		e := r.el("pgNumType")
		if s.pageFormat != "" {
			e.Attrs = append(e.Attrs, attr("fmt", s.pageFormat))
		}
		if s.restart {
			e.Attrs = append(e.Attrs, attr("start", num(s.pageStart)))
		}
		add(e)
	}
	cols := r.attrs("cols", "num", num(s.columns), "space", num(s.columnGap))
	if s.line {
		cols.Attrs = append(cols.Attrs, attr("sep", "1"))
	}
	if n := int(s.columns); n > 1 && len(s.columnWidths) >= n {
		cols.Attrs = append(cols.Attrs, attr("equalWidth", "0"))
		for _, c := range s.columnWidths[:n] {
			cols.Children = append(cols.Children, r.attrs("col", "w", num(c[0]), "space", num(c[1])))
		}
	}
	add(cols)
	if s.valign != "" {
		add(r.val("vAlign", s.valign))
	}
	if s.title {
		add(r.el("titlePg"))
	}
	if s.flow != "" {
		add(r.val("textDirection", s.flow))
	}
	if s.rtl {
		add(r.el("bidi"))
	}
	if s.grid != "" && s.gridLine > 0 {
		add(r.attrs("docGrid", "type", s.grid, "linePitch", num(s.gridLine), "charSpace", num(s.gridChar)))
	}
	return pr
}

// openMargin starts a header or a footer. Those of left pages print where
// pages face each other alone (RTF 1.9.1, Headers and Footers), and [HTML]
// has no pages.
func (r *reader) openMargin(w string) {
	kind := w[:6]
	page := "default"
	switch w[6:] {
	case "l":
		page = "even"
	case "f":
		page = "first"
	case "r":
	}
	if r.web || page == "even" && !r.doc.facing {
		r.skip()
		return
	}
	if r.story.kind != bodyStory {
		// It would take the place of the section's own.
		r.warn(warn.ContentUnsupported, warn.Omitted, "a header or a footer in a text box, a note or another header is left out")
		r.skip()
		return
	}
	r.parts++
	part := "word/" + kind + num(int32(r.parts)) + ".xml" //nolint:gosec // a count of the source's groups, far under 31 bits
	rel := ooxml.RelHeader
	root := "hdr"
	if kind == "footer" {
		rel, root = ooxml.RelFooter, "ftr"
	}
	r.push(&story{part: part, charge: &r.other, kind: marginStory}, func(blocks []*ooxml.Element) {
		kept := r.story.charge
		r.story.charge = &r.other
		e := r.el(root, blocks...)
		r.story.charge = kept
		r.fail(r.pkg.AddTree(part, e, noHold))
		id := r.relate(mainPart, rel, part)
		ref := setAttrs(r.el(kind+"Reference"), "type", page)
		ref.Attrs = append(ref.Attrs, relAttr("id", id))
		r.sect.refs = append(r.sect.refs, ref)
	})
}

// relate adds a relationship of a part to another and returns its id.
func (r *reader) relate(part, kind, target string) string {
	r.parts++
	id := "rId" + num(int32(r.parts)) //nolint:gosec // a count of the source's groups, far under 31 bits
	r.pkg.Relate(part, ooxml.Relationship{ID: id, Type: kind, Target: target})
	return id
}
