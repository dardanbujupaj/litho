package rtf

import (
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/rtf"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// characters are the control words that stand for a character.
var characters = map[string]string{
	"lquote": "\u2018", "rquote": "\u2019", "ldblquote": "\u201C", "rdblquote": "\u201D", "bullet": "\u2022", "endash": "\u2013",
	"emdash": "\u2014", "enspace": "\u2002", "emspace": "\u2003", "qmspace": "\u2005", "zwj": "\u200D", "zwnj": "\u200C",
	"zwbo": "\u200B", "zwnbo": "\u2060", "ltrmark": "\u200E", "rtlmark": "\u200F",
}

// hiddenDests are the destinations, not marked by "\*", whose content is
// not the document's text or is made again from what they stand for. The
// entries of an index and of a table of contents (\xe, \tc, \tcn) are not
// among them: their text is hidden by its own \v, and Word prints that of an
// entry without it.
//
// # Corpus evidence
//
//   - govdocs/rtf 218/218825.rtf: Word prints "Appendix 11", which its
//     writer set as the text of a \tc without \v.
var hiddenDests = map[string]bool{
	"nonshppict": true, "listtext": true, "rxe": true, "filetbl": true, "objdata": true, "objclass": true,
	"objname": true, "shprslt": true, "comment": true, "ftnsep": true, "ftnsepc": true, "ftncn": true, "aftnsep": true, "aftnsepc": true,
	"aftncn": true, "private1": true, "nonesttables": true, "keycode": true,
	"template": true, "buptim": true, "creatim": true, "pntext": true, "revtim": true, "printim": true, "mr1": true, "txe": true, "rsidtbl": true,
	"levelpicture": true, "listpicture": true,
}

// styleKinds are the control words that name a character, a section or a
// table style. "\*" before one, which Word writes in the style sheet for
// readers without such styles (RTF 1.9.1, Style Sheet), starts no
// destination: the word formats the group.
//
// # Corpus evidence
//
//   - govdocs/rtf 913/913186.rtf: Word prints the address of its footers,
//     which stands in a group {\*\cs7 ...}.
var styleKinds = map[string]bool{"cs": true, "ds": true, "ts": true}

// defaults are the values of the control words that mean something else
// than 0 without a number (RTF 1.9.1, Font (Character) Formatting
// Properties).
var defaults = map[string]int{"fs": 24, "afs": 24, "charscalex": 100, "up": 6, "dn": 6, "pnb": 1, "pni": 1}

func (r *reader) word(t rtf.Token) {
	starts, star := r.starts, r.star
	r.starts, r.star = false, false
	w, v := t.Word, t.Value
	if !t.Number {
		v = defaults[w]
	}
	g := r.group()
	if w == "u" {
		if g.dest != inSkip && g.dest != inPicture {
			r.text.Unicode(v, g.fallback)
		}
		return
	}
	if r.text.Stands(w) {
		return
	}
	if w == "uc" {
		g.fallback = rtf.Fallback(v)
		return
	}
	if g.dest == inUnicodePair && (!star || w != "ud") {
		r.skip()
	}
	if g.dest == inSkip {
		return
	}
	if starts && (!star || !styleKinds[w]) {
		if r.destination(w) {
			return
		}
		if star || hiddenDests[w] {
			r.skip()
			return
		}
	}
	on := !t.Number || v != 0
	switch g.dest {
	case inFonts:
		r.fontWord(w, v)
		return
	case inColors:
		r.colorWord(w, v)
		return
	case inLists, inOverrides:
		if r.listWord(w, v) {
			return
		}
		r.stateWord(w, v, on)
	case inPicture:
		r.pictureWord(w, v)
		return
	case inShape:
		r.shapeWord(w, v)
		return
	case inDrawing:
		r.drawingWord(w, v)
		return
	case inForm:
		r.formWord(w, v)
		return
	case inLabel:
		r.labelWord(w, v)
		return
	case inMath:
		r.text.Flush()
		if r.mathWord(w, v) {
			return
		}
	case inBody:
		if strings.HasPrefix(w, "dp") && r.drawing != nil && r.story.kind == boxStory {
			// The place of a text box, written in its text.
			r.drawingWord(w, v)
			return
		}
	case inText, inStyles, inStyle, inInfo, inSkip, inUnicodePair, inAuthors:
	}
	if s, ok := characters[w]; ok {
		r.text.Character(s)
		return
	}
	// What is gathered was formatted by what came before.
	r.text.Flush()
	switch {
	case r.charWord(w, v, on), r.paraWord(w, v, on), r.styleWord(w, v):
	case g.dest == inStyle:
	case g.dest == inBody && r.flowWord(w, v), r.tableWord(w, v), r.story.kind != bodyStory, r.sectWord(w, v), r.docWord(w, v, on):
	}
}

// destination opens the destination w starts, false for a word that starts
// none this reader knows.
func (r *reader) destination(w string) bool {
	g := r.group()
	switch w {
	case "fonttbl":
		g.dest = inFonts
		r.font = nil
		// A table without a group per font ends its last one here.
		r.onClose(func() {
			if g := r.group(); g.text != nil {
				r.nameFont(g.text.String())
			}
		})
	case "colortbl":
		g.dest, r.next = inColors, -1
	case "stylesheet":
		g.dest = inStyles
	case "listtable":
		g.dest = inLists
	case "listoverridetable":
		g.dest = inOverrides
	case "falt":
		if g.dest != inFonts || r.font == nil {
			return false
		}
		f := r.font
		r.gather(func(s string) { f.alt = s })
	case "list", "listlevel", "leveltext", "levelnumbers", "listoverride", "lfolevel", "listname", "liststylename":
		return r.listDest(w)
	case "revtbl":
		g.dest = inAuthors
	case "info":
		g.dest = inInfo
	case "title", "author", "subject", "keywords", "doccomm":
		if g.dest != inInfo {
			return false
		}
		r.gather(func(s string) { r.info[w] = s })
	case "upr":
		g.dest = inUnicodePair
	case "ud":
		// The destination of the \upr around it, whose first half was
		// passed over.
		g.dest = inBody
		if len(r.groups) > 2 {
			g.dest = r.groups[len(r.groups)-3].dest
		}
	case "pict":
		r.openPicture()
	case "shppict", "result", "objattph":
	case "nesttableprops":
		row := r.row
		r.row = rowDef{}
		r.onClose(func() {
			r.mem.Release(int64(cap(r.row.cells)) * cellCost)
			r.row = row
		})
	case "object":
		pictures := r.pictures
		blocks, kids := len(r.story.blocks), len(r.story.kids)+len(r.story.run.kids)
		r.onClose(func() {
			if r.pictures == pictures && len(r.story.blocks) == blocks && len(r.story.kids)+len(r.story.run.kids) == kids {
				r.warn(warn.ContentUnsupported, warn.Omitted, "an embedded object without a picture is left out")
			}
		})
	case "pn":
		if r.web {
			r.skip()
			break
		}
		r.openLabel()
	case "listtext":
		return r.web && g.dest == inBody
	case "pntxta", "pntxtb":
		return r.labelText(w)
	case "pntext":
		if r.web && g.dest == inBody {
			break
		}
		s := r.story
		if s.begun || g.para.list > 0 || g.dest != inBody {
			return false
		}
		r.endRun()
		s.pnfrom = len(s.kids)
		r.onClose(func() {
			r.endRun()
			s.pntext = len(s.kids)
		})
	case "header", "headerl", "headerr", "headerf", "footer", "footerl", "footerr", "footerf":
		r.openMargin(w)
	case "footnote":
		r.openNote()
	case "annotation", "atnid", "atnauthor", "atrfstart", "atrfend", "atnref", "atndate", "atnparent", "atntime", "atnicn":
		return r.remarkDest(w)
	case "bkmkstart":
		r.gather(func(s string) { r.mark(s, true) })
	case "bkmkend":
		r.gather(func(s string) { r.mark(s, false) })
	case "field":
		r.openField()
	case "fldinst":
		r.openCode()
	case "fldrslt":
		r.openResult()
	case "formfield":
		r.openForm()
	case "ffname", "ffdeftext", "ffl", "ffformat", "ffhelptext", "ffstattext", "ffentrymcr", "ffexitmcr":
		if g.dest != inForm {
			return false
		}
		r.gather(func(s string) { r.formText(w, s) })
	case "shp":
		r.openShape(false)
	case "shpgrp":
		r.openShape(true)
	case "shpinst":
		if g.dest != inShape {
			return false
		}
	case "sp", "sn", "sv", "shptxt", "picprop", "hl", "hlsrc", "hlloc", "hlfr":
		return r.shapeDest(w)
	case "do":
		r.openDrawing()
	case "dptxbxtext":
		return r.drawingText()
	case "background":
		r.openBackground()
	case "mmath", "mmathPict":
		return r.mathDest(w)
	default:
		if strings.HasPrefix(w, "m") && (g.dest == inMath || w == "moMath" || w == "moMathPara") {
			return r.mathDest(w)
		}
		return false
	}
	return true
}

// flowWord reads a control word of the text's flow.
func (r *reader) flowWord(w string, v int) bool {
	switch w {
	case "par":
		r.endPara(false)
	case "sect":
		r.endSection()
	case "cell", "nestcell":
		r.endCell(w == "nestcell")
	case "row", "nestrow":
		r.endRow(w == "nestrow")
	case "tab":
		r.addElem(r.el("tab"))
	case "fldlock":
		if n := len(r.fields); n > 0 {
			b := r.fields[n-1].begin
			b.Attrs = append(b.Attrs, attr("fldLock", "1"))
		}
	case "ptabldot", "ptablnone", "ptablmdot", "ptablminus", "ptabluscore":
		return true
	case "line":
		r.addElem(r.el("br"))
	case "lbr":
		r.addElem(r.attrs("br", "type", "textWrapping", "clear", [...]string{"none", "left", "right", "all"}[min(max(v, 0), 3)]))
	case "page":
		r.addElem(r.val2("br", "type", "page"))
	case "column":
		r.addElem(r.val2("br", "type", "column"))
	case "chpgn":
		r.simpleField("PAGE", "1")
	case "sectnum":
		r.simpleField("SECTION", "1")
	case "chdate":
		r.simpleField("DATE", "")
	case "chdpl":
		r.simpleField(`DATE \@ "dddd, MMMM d, yyyy"`, "")
	case "chdpa":
		r.simpleField(`DATE \@ "ddd, MMM d, yyyy"`, "")
	case "chtime":
		r.simpleField("TIME", "")
	case "chftn":
		if r.story.kind == noteStory {
			if c := &r.group().char; c.vert == 0 {
				// The converter raises a number that states no place.
				defer func() { c.vert = 0 }()
				c.vert = 2
			}
			r.addElem(r.el(r.noteName() + "Ref"))
		} else {
			r.story.noteRef = true
		}
	case "ftnalt":
		r.story.endnote = true
		if r.story.kind == noteStory {
			r.story.part = "word/endnotes.xml"
		}
	case "chftnsep", "chftnsepc", "chatn":
	default:
		return false
	}
	return true
}

func (r *reader) val2(local, name, v string) *ooxml.Element { return r.attrs(local, name, v) }

// toggles are the on or off control words of a run and their complex
// script forms.
var toggles = map[string]uint32{
	"b": bold, "i": italic, "ab": bold, "ai": italic, "caps": caps, "acaps": caps, "scaps": smallCaps, "ascaps": smallCaps, "strike": strike, "astrike": strike,
	"striked": doubleStrike, "v": hidden, "outl": outline, "aoutl": outline, "shad": shadow, "ashad": shadow, "embo": emboss, "impr": imprint,
	"webhidden": webHidden, "revised": inserted, "deleted": deleted,
}

// charWord reads a control word of character formatting (RTF 1.9.1, Font
// (Character) Formatting Properties).
func (r *reader) charWord(w string, v int, on bool) bool {
	g := r.group()
	c := &g.char
	if f, ok := toggles[w]; ok {
		if g.slot == fontCS && (f == bold || f == italic) {
			f <<= 2 // boldCS, italicCS
		} else if w == "strike" || w == "striked" {
			c.set(strike|doubleStrike, false)
		}
		c.set(f, on)
		return true
	}
	if u, ok := underlineWords[w]; ok {
		if !on {
			u = 0
		}
		c.underline = u
		return true
	}
	switch w {
	case "plain":
		*c, g.slot = r.plain(), -1
		g.font = r.defFont[0]
	case "f", "af":
		r.setFont(clamp32(v), w == "f")
	case "fs", "afs":
		if g.slot == fontCS {
			c.sizeCS = clamp16(v)
		} else {
			c.size = clamp16(v)
			if w == "fs" && g.slot < 0 {
				c.sizeCS = c.size
			}
		}
	case "ltrch", "rtlch":
		c.set(rtlRun, w == "rtlch")
		if g.slot = -1; w == "rtlch" {
			g.slot = fontCS
		}
	case "loch":
		g.slot = fontASCII
	case "hich":
		g.slot = fontHAnsi
	case "dbch":
		g.slot = fontEastAsia
	case "fcs", "cchs", "insrsid", "charrsid", "langnp", "langfenp", "noproof", "cgrid":
	case "lang", "alang":
		if g.slot == fontCS {
			c.lang[2] = clamp32(v)
		} else {
			c.lang[0] = clamp32(v)
		}
	case "langfe":
		c.lang[1] = clamp32(v)
	case "cf":
		c.color = clamp32(v)
	case "cb", "chcbpat":
		if c.shade.back = clamp32(v); w == "cb" && v == 0 {
			c.shade = noShade
		}
	case "chcfpat":
		c.shade.fore = clamp32(v)
	case "chshdng":
		c.shade.pct = clamp16(v)
	case "highlight":
		c.highlight = clamp32(v)
	case "ulc":
		c.ulColor = clamp32(v)
	case "super":
		c.vert = 1
	case "sub":
		c.vert = -1
	case "nosupersub":
		c.vert = 0
	case "up", "dn":
		if w == "dn" {
			v = -v
		}
		c.raise = clamp16(v)
	case "expndtw":
		c.spacing = clamp16(v)
	case "expnd":
		// In quarters of a point. An \expndtw within the same quarter states
		// it finer, and stays.
		if q := clamp16(v); c.spacing/5 != q {
			c.spacing = clamp16(5 * int(q))
		}
	case "charscalex":
		c.scale = clamp16(max(1, min(v, 600)))
	case "kerning":
		c.kern = clamp16(v)
	case "accnone":
		c.emphasis = 0
	case "accdot":
		c.emphasis = 1
	case "acccomma":
		c.emphasis = 2
	case "acccircle":
		c.emphasis = 3
	case "accunderdot":
		c.emphasis = 4
	case "chbrdr":
		r.targets = []*border{&c.border}
	case "cs":
		if g.dest == inStyle {
			r.style.kind, r.style.num = "character", clamp32(v)
			return true
		}
		c.style = clamp32(v)
	case "revauth", "revauthdel":
		c.author = clamp32(v)
	default:
		if p, ok := patternWords[strings.TrimPrefix(w, "chbg")]; ok && strings.HasPrefix(w, "chbg") {
			c.shade.pattern = p
			return true
		}
		return false
	}
	return true
}

// alignWords are the control words of alignNames.
var alignWords = map[string]uint8{"ql": 1, "qc": 2, "qr": 3, "qj": 4, "qd": 5, "qk": 6, "qt": 9}

// tabWords are the control words of a tab stop's kind and of its leader.
var tabWords = map[string]uint8{"tqr": 1, "tqc": 2, "tqdec": 3}

var tabLeaders = map[string]uint8{"tldot": 1, "tlmdot": 2, "tlhyph": 3, "tlul": 4, "tlth": 5, "tleq": 6}

// paraFlags are the on or off control words of a paragraph.
var paraFlags = map[string]uint32{
	"keep": keepLines, "keepn": keepNext, "pagebb": pageBefore, "noline": noLineNumbers, "contextualspace": contextual,
	"sbauto": autoBefore, "saauto": autoAfter, "indmirror": mirrorInd, "intbl": inTable, "slmult": lineMult,
}

// paraWord reads a control word of paragraph formatting (RTF 1.9.1,
// Paragraph Formatting Properties).
func (r *reader) paraWord(w string, v int, on bool) bool {
	g := r.group()
	p := &g.para
	if f, ok := paraFlags[w]; ok {
		p.set(f, on)
		return true
	}
	if a, ok := alignWords[w]; ok {
		p.align = a
		if w == "qk" {
			p.align += uint8(min(max(v, 0)/10, 2)) //nolint:gosec // at most 2
		}
		return true
	}
	if k, ok := tabWords[w]; ok {
		p.tabKind = k
		return true
	}
	if k, ok := tabLeaders[w]; ok {
		p.tabLeader = k
		return true
	}
	if b, ok := borderWords[w]; ok {
		r.eachBorder(func(t *border) {
			if t.style = b; t.width == 0 {
				t.width = borderWidth
			}
		})
		return true
	}
	n := clamp32(v)
	switch w {
	case "pard":
		*p = r.pard()
	case "s":
		p.style = n
	case "outlinelevel":
		p.outline = int8(max(-1, min(v, 9))) //nolint:gosec // clamped on the line
	case "li":
		p.li = n
	case "ri":
		p.ri = n
	case "fi":
		p.fi = n
	case "lin":
		p.lin, p.linSet = n, true
	case "rin":
		p.rin, p.rinSet = n, true
	case "sb":
		p.before = n
	case "sa":
		p.after = n
	case "sl":
		p.line = n
	case "widctlpar", "nowidctlpar":
		p.set(widow, w == "widctlpar")
	case "ltrpar", "rtlpar":
		p.set(rtlPara, w == "rtlpar")
	case "itap":
		if p.nest = n; v <= 0 {
			p.set(inTable, false)
		} else {
			p.set(inTable, true)
		}
	case "ls":
		p.list = n
	case "ilvl":
		p.level = int8(max(0, min(v, maxListLevels-1))) //nolint:gosec // clamped on the line
	case "tx", "tb":
		r.addTab(p, n, w == "tb")
	case "aspalpha":
		p.set(noSpaceDE, !on)
	case "aspnum":
		p.set(noSpaceDN, !on)
	case "nosnaplinegrid":
		p.set(noSnap, true)
	case "nowwrap":
		p.set(noWordWrap, true)
	case "nooverflow":
		p.set(noOverflow, true)
	case "faauto":
		p.valign = 0
	case "fahang":
		p.valign = 1
	case "facenter":
		p.valign = 2
	case "faroman":
		p.valign = 3
	case "favar":
		p.valign = 0
	case "fafixed":
		p.valign = 4
	case "brdrt", "brdrl", "brdrb", "brdrr", "brdrbtw", "brdrbar":
		side := map[string]int{"brdrt": top, "brdrl": left, "brdrb": bottom, "brdrr": right, "brdrbtw": between, "brdrbar": bar}[w]
		r.targets = []*border{&p.borders[side]}
	case "box":
		r.targets = []*border{&p.borders[top], &p.borders[left], &p.borders[bottom], &p.borders[right]}
	case "brdrw":
		r.eachBorder(func(t *border) { t.width = clamp16(max(v, 0)) })
	case "brsp":
		r.eachBorder(func(t *border) { t.space = clamp16(max(v, 0)) })
	case "brdrcf":
		r.eachBorder(func(t *border) { t.color = n })
	case "cbpat":
		p.shade.back = n
	case "cfpat":
		p.shade.fore = n
	case "shading":
		p.shade.pct = clamp16(v)
	default:
		if k, ok := patternWords[strings.TrimPrefix(w, "bg")]; ok && strings.HasPrefix(w, "bg") {
			p.shade.pattern = k
			return true
		}
		return r.frameWord(w, v, p)
	}
	return true
}

// eachBorder sets the borders the last border word named.
func (r *reader) eachBorder(set func(*border)) {
	for _, t := range r.targets {
		set(t)
	}
}

// maxTabs is the most tab stops Word gives a paragraph (MS-DOC,
// PChgTabsAdd: cTabs is at most 64), which leave out no text.
const maxTabs = 64

func (r *reader) addTab(p *paraProps, pos int32, isBar bool) {
	kind, leader := [...]string{"left", "right", "center", "decimal"}[p.tabKind], [...]string{"none", "dot", "middleDot", "hyphen", "underscore", "heavy", "none"}[p.tabLeader]
	if isBar {
		kind = "bar"
	}
	p.tabKind, p.tabLeader = 0, 0
	if strings.Count(p.tabs, ";") < maxTabs {
		p.tabs += num(pos) + "," + kind + "," + leader + ";"
	}
}

// frameWord reads a control word of a frame.
func (r *reader) frameWord(w string, v int, p *paraProps) bool {
	f := &p.frame
	n := clamp32(v)
	switch w {
	case "absw":
		f.w = n
	case "absh":
		f.h, f.exactH = max(n, -n), v < 0
		if v == 0 {
			return true
		}
	case "posx", "posnegx":
		f.x, f.xSet, f.xAlign = n, true, 0
	case "posy", "posnegy":
		f.y, f.ySet, f.yAlign = n, true, 0
	case "phmrg":
		f.hAnchor = 1
	case "phpg":
		f.hAnchor = 2
	case "phcol":
		f.hAnchor = 0
	case "pvmrg":
		f.vAnchor = 0
	case "pvpara":
		f.vAnchor = 1
	case "pvpg":
		f.vAnchor = 2
	case "posxl", "posxc", "posxr", "posxi", "posxo":
		f.xAlign = map[string]uint8{"posxl": 1, "posxc": 2, "posxr": 3, "posxi": 4, "posxo": 5}[w]
	case "posyt", "posyc", "posyb", "posyin", "posyout", "posyil":
		f.yAlign = map[string]uint8{"posyt": 1, "posyc": 2, "posyb": 3, "posyin": 4, "posyout": 5, "posyil": 6}[w]
	case "dxfrtext":
		f.hx, f.hy = n, n
		return true
	case "dfrmtxtx":
		f.hx = n
		return true
	case "dfrmtxty":
		f.hy = n
		return true
	case "nowrap":
		f.wrap = 1
	case "overlay":
		f.wrap = 4
	case "wraparound", "wrapdefault":
		f.wrap = 0
		return true
	case "wraptight":
		f.wrap = 3
	case "wrapthrough":
		f.wrap = 4
	case "dropcapli":
		f.lines = uint8(max(1, min(v, 10))) //nolint:gosec // clamped on the line
	case "dropcapt":
		f.dropCap = uint8(max(0, min(v, 2))) //nolint:gosec // clamped on the line
	default:
		return false
	}
	f.on = true
	return true
}
