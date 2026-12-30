package rtf

import (
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/rtf"
)

// label is the numbering a \pn gives a paragraph (RTF 1.9.1, Bullets and
// Numbering), as Word 6 and Word 95 wrote it.
type label struct {
	format        string
	before, after string
	font, size    int32
	start         int
	// silent numbers the paragraph without showing the number
	// (\pnlvlcont).
	silent bool
	// bold and italic are the number's own, "" for the paragraph's.
	bold, italic string
}

// pnFormats are the control words of a label's number format.
var pnFormats = map[string]string{
	"pncard": "cardinalText", "pndec": "decimal", "pnucltr": "upperLetter", "pnucrm": "upperRoman", "pnlcltr": "lowerLetter", "pnlcrm": "lowerRoman",
	"pnord": "ordinal", "pnordt": "ordinalText", "pnlvlblt": "bullet",
}

// firstLabel is the number of the first w:num a \pn makes, past those of
// \ls: Word numbers its lists up to 2,047 (RTF 1.9.1, List Override Table).
const firstLabel = 1 << 20

// openLabel reads a \pn.
func (r *reader) openLabel() {
	r.group().dest = inLabel
	r.label = &label{font: -1, start: 1}
	r.onClose(func() {
		l := *r.label
		if l.format == "" || l.silent {
			return
		}
		s := r.story
		if s.pntext > s.pnfrom {
			// The label as text, which the numbering makes again.
			r.endRun()
			s.kids = append(s.kids[:s.pnfrom], s.kids[s.pntext:]...)
			s.begun, s.pntext, s.pnfrom = len(s.kids) > 0, 0, 0
		}
		if r.lastLabel != l {
			r.labels++
			r.lastLabel, r.lastNum = l, r.labels
			r.addLabel(&l)
		}
		p := &r.groups[len(r.groups)-2].para
		p.list, p.level = clamp32(firstLabel+r.lastNum), 0
	})
}

// addLabel makes the numbering of l.
func (r *reader) addLabel(l *label) {
	id := strconv.Itoa(firstLabel + r.labels)
	text := l.before + "%1" + l.after
	if l.format == "bullet" {
		text = l.before
	}
	lvl := r.attrs("lvl", "ilvl", "0")
	lvl.Children = []*ooxml.Element{
		r.val("start", strconv.Itoa(l.start)), r.val("numFmt", l.format), r.val("suff", "tab"), r.val("lvlText", text), r.val("lvlJc", "left"),
	}
	var run []*ooxml.Element
	if name := r.fontName(l.font); name != "" {
		run = append(run, r.attrs("rFonts", "ascii", name, "hAnsi", name))
	}
	if l.bold != "" {
		run = append(run, r.val("b", l.bold))
	}
	if l.italic != "" {
		run = append(run, r.val("i", l.italic))
	}
	if l.size > 0 {
		run = append(run, r.val("sz", num(l.size)))
	}
	if len(run) > 0 {
		lvl.Children = append(lvl.Children, r.el("rPr", run...))
	}
	abstract := r.attrs("abstractNum", "abstractNumId", id)
	abstract.Children = []*ooxml.Element{lvl}
	number := r.attrs("num", "numId", id)
	number.Children = []*ooxml.Element{r.val("abstractNumId", id)}
	r.lists.labels = append(r.lists.labels, abstract)
	r.lists.labelNums = append(r.lists.labelNums, number)
}

func (r *reader) labelWord(w string, v int) {
	l := r.label
	toggle := func() string {
		if v == 0 {
			return "0"
		}
		return "1"
	}
	if f, ok := pnFormats[w]; ok {
		if l.format != "bullet" {
			l.format = f
		}
		return
	}
	switch w {
	case "pnlvlbody":
		if l.format == "" {
			l.format = "decimal"
		}
	case "pnlvlcont":
		l.silent = true
	case "pnf":
		l.font = clamp32(v)
	case "pnb":
		l.bold = toggle()
	case "pni":
		l.italic = toggle()
	case "pnfs":
		l.size = clamp32(v)
	case "pnstart":
		l.start = max(v, 0)
	default:
		if n, ok := strings.CutPrefix(w, "pnlvl"); ok && n == "" && l.format == "" {
			l.format = "decimal"
		}
	}
}

// labelText reads the text before or after a label's number.
func (r *reader) labelText(w string) bool {
	g := r.group()
	if g.dest != inLabel {
		return false
	}
	l := r.label
	if f := r.fonts[l.font]; f != nil && f.charset == rtf.SymbolCharset {
		g.charset = rtf.SymbolCharset
	}
	r.gather(func(string) {})
	b := g.text
	g.end = func() {
		if w == "pntxtb" {
			l.before = b.String()
		} else {
			l.after = b.String()
		}
	}
	return true
}
