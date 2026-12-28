package rtf

import (
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// The character properties that are on or off.
const (
	bold uint32 = 1 << iota
	italic
	boldCS
	italicCS
	caps
	smallCaps
	strike
	doubleStrike
	hidden
	outline
	shadow
	emboss
	imprint
	rtlRun
	webHidden
	inserted
	deleted
)

// The slots of a run's fonts, as w:rFonts names them.
const (
	fontASCII = iota
	fontHAnsi
	fontEastAsia
	fontCS
)

// border is one border (RTF 1.9.1, Paragraph Borders): its style, an index
// of borderStyles, its width and its space from the text in twips, and its
// color.
type border struct {
	style        uint8
	width, space int16
	color        int32
}

// charProps are the formatting of a run (RTF 1.9.1, Font (Character)
// Formatting Properties). A font or a language is -1 when the text states
// none; a color is an index of the color table, 0 for the automatic one.
type charProps struct {
	fonts        [4]int32
	flags        uint32
	size, sizeCS int16
	underline    uint8
	vert         int8 // 1 superscript, -1 subscript, 2 on the line where 0 states nothing
	emphasis     uint8
	ulColor      int32
	color        int32
	highlight    int32
	shade        shading
	spacing      int16
	scale        int16
	kern         int16
	raise        int16
	lang         [3]int32
	border       border
	style        int32
	author       int32
}

// shading is a background (RTF 1.9.1, Paragraph Shading): the share of
// pattern color in hundredths of a percent, or a pattern, an index of
// patterns, over the fill color, -1 for none.
type shading struct {
	pct        int16
	pattern    uint8
	fore, back int32
}

var noShade = shading{fore: -1, back: -1}

// frame places a paragraph out of the flow (RTF 1.9.1, Positioned Objects
// and Frames).
type frame struct {
	x, y, w, h             int32
	hx, hy                 int32
	hAnchor, vAnchor       uint8 // 0 column or margin, 1 margin or paragraph, 2 page
	xAlign, yAlign         uint8
	wrap                   uint8
	dropCap, lines         uint8
	xSet, ySet, on, exactH bool
}

// The sides of a paragraph, a page, a row or a cell.
const (
	top = iota
	left
	bottom
	right
	between // inside horizontal of a row
	bar     // inside vertical of a row
	sides
)

var sideNames = [sides]string{"top", "left", "bottom", "right", "between", "bar"}

// The paragraph properties that are on or off.
const (
	keepNext uint32 = 1 << iota
	keepLines
	pageBefore
	widow
	contextual
	noLineNumbers
	rtlPara
	inTable
	noSnap
	noSpaceDE
	noSpaceDN
	autoBefore
	autoAfter
	mirrorInd
	lineMult
	noWordWrap
	noOverflow
)

// paraProps are the formatting of a paragraph (RTF 1.9.1, Paragraph
// Formatting Properties), its lengths in twips. tabs holds the tab stops as
// "pos,kind,leader;" each, so that two properties compare with ==.
type paraProps struct {
	style                int32
	flags                uint32
	align                uint8
	valign               uint8
	outline              int8
	level                int8
	list                 int32
	li, ri, fi, lin, rin int32
	before, after, line  int32
	nest                 int32
	borders              [sides]border
	shade                shading
	tabs                 string
	frame                frame
	tabKind, tabLeader   uint8
	linSet, rinSet       bool
}

func (c *charProps) set(flag uint32, on bool) {
	if on {
		c.flags |= flag
	} else {
		c.flags &^= flag
	}
}

func (p *paraProps) set(flag uint32, on bool) {
	if on {
		p.flags |= flag
	} else {
		p.flags &^= flag
	}
}

// The values of w:jc by paraProps.align.
var alignNames = [...]string{"", "left", "center", "right", "both", "distribute", "lowKashida", "mediumKashida", "highKashida", "thaiDistribute"}

// underlineNames are the values of w:u, by charProps.underline.
var underlineNames = [...]string{
	"none", "single", "dotted", "dash", "dotDash", "dotDotDash", "double", "wavyHeavy", "dashLong", "thick", "dottedHeavy",
	"dashedHeavy", "dashDotHeavy", "dashDotDotHeavy", "dashLongHeavy", "wavyDouble", "words", "wave",
}

// underlineWords are the control words of underlineNames.
var underlineWords = map[string]uint8{
	"ulnone": 0, "ul": 1, "uld": 2, "uldash": 3, "uldashd": 4, "uldashdd": 5, "uldb": 6, "ulhwave": 7, "ulldash": 8, "ulth": 9,
	"ulthd": 10, "ulthdash": 11, "ulthdashd": 12, "ulthdashdd": 13, "ulthldash": 14, "ululdbwave": 15, "ulw": 16, "ulwave": 17,
}

// borderStyles are the values of a border's w:val, by border.style.
var borderStyles = [...]string{
	"", "single", "thick", "double", "dotted", "dashed", "dashSmallGap", "dotDash", "dotDotDash", "triple",
	"thinThickSmallGap", "thickThinSmallGap", "thinThickThinSmallGap", "thinThickMediumGap", "thickThinMediumGap", "thinThickThinMediumGap",
	"thinThickLargeGap", "thickThinLargeGap", "thinThickThinLargeGap", "wave", "doubleWave", "dashDotStroked", "threeDEmboss", "threeDEngrave",
	"inset", "outset", "nil",
}

// borderWidth is the width, in twips, of a border that states none, as Word
// draws it.
const borderWidth = 15

// borderNone is the index of borderStyles that states no border.
const borderNone = uint8(len(borderStyles) - 1)

// borderWords are the control words of borderStyles.
var borderWords = map[string]uint8{
	"brdrs": 1, "brdrsh": 1, "brdrhair": 1, "brdrframe": 1, "brdrth": 2, "brdrdb": 3, "brdrdot": 4, "brdrdash": 5, "brdrdashsm": 6,
	"brdrdashd": 7, "brdrdashdot": 7, "brdrdashdd": 8, "brdrdashdotdot": 8, "brdrtriple": 9,
	"brdrtnthsg": 10, "brdrthtnsg": 11, "brdrtnthtnsg": 12, "brdrtnthmg": 13, "brdrthtnmg": 14, "brdrtnthtnmg": 15,
	"brdrtnthlg": 16, "brdrthtnlg": 17, "brdrtnthtnlg": 18, "brdrwavy": 19, "brdrwavydb": 20, "brdrdashdotstr": 21,
	"brdremboss": 22, "brdrengrave": 23, "brdrinset": 24, "brdroutset": 25, "brdrnone": borderNone, "brdrnil": borderNone, "brdrtbl": borderNone,
}

// patterns are the values of a shading's w:val, by shading.pattern.
var patterns = [...]string{
	"", "horzStripe", "vertStripe", "reverseDiagStripe", "diagStripe", "horzCross", "diagCross",
	"thinHorzStripe", "thinVertStripe", "thinReverseDiagStripe", "thinDiagStripe", "thinHorzCross", "thinDiagCross",
}

// patternWords are the endings of the control words of patterns, after
// "bg", "chbg", "clbg" or "trbg".
var patternWords = map[string]uint8{
	"dkhoriz": 1, "dkhor": 1, "dkvert": 2, "dkfdiag": 3, "dkbdiag": 4, "dkcross": 5, "dkdcross": 6,
	"horiz": 7, "vert": 8, "fdiag": 9, "bdiag": 10, "cross": 11, "dcross": 12,
}

// highlights names the colors w:highlight takes.
var highlights = map[uint32]string{
	0x000000: "black", 0x0000FF: "blue", 0x00FFFF: "cyan", 0x00FF00: "green", 0xFF00FF: "magenta", 0xFF0000: "red", 0xFFFF00: "yellow",
	0xFFFFFF: "white", 0x000080: "darkBlue", 0x008080: "darkCyan", 0x008000: "darkGreen", 0x800080: "darkMagenta", 0x800000: "darkRed",
	0x808000: "darkYellow", 0x808080: "darkGray", 0xC0C0C0: "lightGray",
}

func num[T int | int8 | int16 | int32 | int64](v T) string { return strconv.FormatInt(int64(v), 10) }

// clamp16 returns v within 16 bits, what the numbers of a run hold.
func clamp16(v int) int16 { return int16(max(-1<<15, min(v, 1<<15-1))) } //nolint:gosec // clamped on the line

// clamp32 returns v within 30 bits: a parameter is one of 32 bits, and the
// sum of three lengths fits them.
func clamp32(v int) int32 { return int32(max(-1<<29, min(v, 1<<29))) } //nolint:gosec // clamped on the line

// color returns the w:val of a color of the table, "auto" for the
// automatic one.
func (r *reader) color(i int32) string {
	if i < 0 || int(i) >= len(r.colors) || r.colors[i] < 0 {
		return "auto"
	}
	return hexColor(uint32(r.colors[i])) //nolint:gosec // 24 bits, checked not negative
}

func hexColor(c uint32) string {
	const digits = "0123456789ABCDEF"
	b := make([]byte, 6)
	for i := range b {
		b[i] = digits[c>>(20-4*i)&0xF]
	}
	return string(b)
}

// toggle adds the on or off property local when it differs from the base.
func (r *reader) toggle(out []*ooxml.Element, local string, on, base bool) []*ooxml.Element {
	switch {
	case on == base:
		return out
	case on:
		return append(out, r.el(local))
	}
	return append(out, r.val(local, "0"))
}

// runProps returns what a run of properties p states over the base of its
// paragraph's style, its w:rPr's children.
func (r *reader) runProps(p, base *charProps) []*ooxml.Element {
	var out []*ooxml.Element
	if s := r.charStyles[p.style]; p.style != base.style && s != "" {
		out = append(out, r.val("rStyle", s))
	}
	if p.fonts != base.fonts {
		var kv []string
		for i, name := range [4]string{"ascii", "hAnsi", "eastAsia", "cs"} {
			if f := r.fontName(p.fonts[i]); f != "" && (p.fonts[i] != base.fonts[i]) {
				kv = append(kv, name, f)
			}
		}
		if len(kv) > 0 {
			out = append(out, r.attrs("rFonts", kv...))
		}
	}
	for _, t := range [...]struct {
		flag  uint32
		local string
	}{
		{bold, "b"},
		{boldCS, "bCs"},
		{italic, "i"},
		{italicCS, "iCs"},
		{caps, "caps"},
		{smallCaps, "smallCaps"},
		{strike, "strike"},
		{doubleStrike, "dstrike"},
		{outline, "outline"},
		{shadow, "shadow"},
		{emboss, "emboss"},
		{imprint, "imprint"},
		{hidden, "vanish"},
	} {
		out = r.toggle(out, t.local, p.flags&t.flag != 0, base.flags&t.flag != 0)
	}
	if p.color != base.color {
		out = append(out, r.val("color", r.color(p.color)))
	}
	if p.spacing != base.spacing {
		out = append(out, r.val("spacing", num(p.spacing)))
	}
	if p.scale != base.scale {
		out = append(out, r.val("w", num(p.scale)))
	}
	if p.kern != base.kern {
		out = append(out, r.val("kern", num(p.kern)))
	}
	if p.raise != base.raise {
		out = append(out, r.val("position", num(p.raise)))
	}
	if p.size != base.size {
		out = append(out, r.val("sz", num(p.size)))
	}
	if p.sizeCS != base.sizeCS {
		out = append(out, r.val("szCs", num(p.sizeCS)))
	}
	if p.highlight != base.highlight {
		name := "none"
		if p.highlight > 0 && int(p.highlight) < len(r.colors) && r.colors[p.highlight] >= 0 {
			name = highlights[uint32(r.colors[p.highlight])] //nolint:gosec // 24 bits, checked not negative
		}
		if name != "" {
			out = append(out, r.val("highlight", name))
		} else if p.shade == noShade {
			out = append(out, r.attrs("shd", "val", "clear", "color", "auto", "fill", r.color(p.highlight)))
		}
	}
	if p.underline != base.underline || p.ulColor != base.ulColor {
		u := r.val("u", underlineNames[p.underline])
		if p.ulColor > 0 {
			u.Attrs = append(u.Attrs, attr("color", r.color(p.ulColor)))
		}
		out = append(out, u)
	}
	if p.border != base.border {
		if e := r.border("bdr", p.border); e != nil {
			out = append(out, e)
		}
	}
	if p.shade != base.shade {
		out = append(out, r.shading(p.shade))
	}
	if p.vert != base.vert {
		out = append(out, r.val("vertAlign", [...]string{"subscript", "baseline", "superscript", "baseline"}[p.vert+1]))
	}
	out = r.toggle(out, "rtl", p.flags&rtlRun != 0, base.flags&rtlRun != 0)
	if p.emphasis != base.emphasis {
		out = append(out, r.val("em", [...]string{"none", "dot", "comma", "circle", "underDot"}[p.emphasis]))
	}
	if p.lang != base.lang {
		var kv []string
		for i, name := range [3]string{"val", "eastAsia", "bidi"} {
			if l := numfmt.LanguageOfLCID(int(p.lang[i])); l != "" {
				kv = append(kv, name, l)
			}
		}
		if len(kv) > 0 {
			out = append(out, r.attrs("lang", kv...))
		}
	}
	return out
}

// border returns the border b as the element local, nil for one the source
// does not state.
func (r *reader) border(local string, b border) *ooxml.Element {
	if b.style == 0 {
		return nil
	}
	if b.style == borderNone {
		return r.val(local, "nil")
	}
	// Twips to eighths of a point.
	sz := max(int(b.width)*2/5, 2)
	return r.attrs(local, "val", borderStyles[b.style], "sz", num(sz), "space", num(max(b.space, 0)/20), "color", r.color(b.color))
}

// shading returns the w:shd of s.
func (r *reader) shading(s shading) *ooxml.Element {
	val := "clear"
	switch {
	case s.pattern > 0:
		val = patterns[s.pattern]
	case s.pct >= 10000:
		val = "solid"
	case s.pct >= 250:
		val = "pct" + num(shadePercent(int(s.pct)))
	}
	fill := "auto"
	if s.back >= 0 {
		fill = r.color(s.back)
	}
	fore := "auto"
	if s.fore >= 0 {
		fore = r.color(s.fore)
	}
	return r.attrs("shd", "val", val, "color", fore, "fill", fill)
}

// shadePercent returns the percentage ST_Shd names nearest to v hundredths
// of a percent.
func shadePercent(v int) int {
	best := 5
	for _, p := range [...]int{5, 10, 12, 15, 20, 25, 30, 35, 37, 40, 45, 50, 55, 60, 62, 65, 70, 75, 80, 85, 87, 90, 95} {
		if abs(v-p*100) < abs(v-best*100) {
			best = p
		}
	}
	return best
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// paraElems returns what a paragraph of properties p states over the
// base of its style, its w:pPr's children but the mark's and the
// section's.
func (r *reader) paraElems(p, base *paraProps) []*ooxml.Element {
	var out []*ooxml.Element
	flag := func(local string, f uint32) {
		out = r.toggle(out, local, p.flags&f != 0, base.flags&f != 0)
	}
	flag("keepNext", keepNext)
	flag("keepLines", keepLines)
	flag("pageBreakBefore", pageBefore)
	if p.frame.on && r.story.kind != boxStory {
		out = append(out, r.framePr(&p.frame))
	}
	flag("widowControl", widow)
	if p.list > 0 {
		out = append(out, r.el("numPr", r.val("ilvl", num(p.level)), r.val("numId", num(p.list))))
	}
	flag("suppressLineNumbers", noLineNumbers)
	if p.borders != base.borders {
		var kids []*ooxml.Element
		for i, b := range p.borders {
			if e := r.border(sideNames[i], b); e != nil {
				kids = append(kids, e)
			} else if base.borders[i].style != 0 {
				kids = append(kids, r.val(sideNames[i], "nil"))
			}
		}
		out = append(out, r.el("pBdr", kids...))
	}
	if p.shade != base.shade {
		out = append(out, r.shading(p.shade))
	}
	if p.tabs != base.tabs {
		var kids []*ooxml.Element
		kept := ";" + p.tabs
		for t := range strings.SplitSeq(base.tabs, ";") {
			if pos, _, ok := strings.Cut(t, ","); ok && !strings.Contains(kept, ";"+pos+",") {
				kids = append(kids, r.attrs("tab", "val", "clear", "pos", pos))
			}
		}
		for t := range strings.SplitSeq(p.tabs, ";") {
			if f := strings.Split(t, ","); len(f) == 3 {
				kids = append(kids, r.attrs("tab", "val", f[1], "leader", f[2], "pos", f[0]))
			}
		}
		out = append(out, r.el("tabs", kids...))
	}
	out = r.toggle(out, "snapToGrid", p.flags&noSnap == 0, base.flags&noSnap == 0)
	out = r.toggle(out, "wordWrap", p.flags&noWordWrap == 0, base.flags&noWordWrap == 0)
	out = r.toggle(out, "overflowPunct", p.flags&noOverflow == 0, base.flags&noOverflow == 0)
	out = r.toggle(out, "autoSpaceDE", p.flags&noSpaceDE == 0, base.flags&noSpaceDE == 0)
	out = r.toggle(out, "autoSpaceDN", p.flags&noSpaceDN == 0, base.flags&noSpaceDN == 0)
	flag("bidi", rtlPara)
	const spacingFlags = autoBefore | autoAfter | lineMult
	if p.before != base.before || p.after != base.after || p.line != base.line || (p.flags^base.flags)&spacingFlags != 0 {
		out = append(out, r.spacing(p))
	}
	if p.indents() != base.indents() || p.list > 0 {
		li, ri, fi := p.indents().li, p.indents().ri, p.fi
		kv := []string{"left", num(li), "right", num(ri)}
		if fi < 0 {
			kv = append(kv, "hanging", num(-fi))
		} else {
			kv = append(kv, "firstLine", num(fi))
		}
		out = append(out, r.attrs("ind", kv...))
	}
	flag("contextualSpacing", contextual)
	if p.align != base.align || (p.flags^base.flags)&rtlPara != 0 && p.align != 0 {
		name := alignNames[p.align]
		if p.flags&rtlPara != 0 {
			// w:jc names the start and the end of the line, \ql and \qr
			// its left and right.
			switch name {
			case "left":
				name = "right"
			case "right":
				name = "left"
			}
		}
		if name == "" {
			name = "left"
		}
		out = append(out, r.val("jc", name))
	}
	if p.valign != base.valign {
		out = append(out, r.val("textAlignment", [...]string{"auto", "top", "center", "baseline", "bottom"}[p.valign]))
	}
	if p.outline != base.outline {
		v := p.outline
		if v < 0 {
			v = 9
		}
		out = append(out, r.val("outlineLvl", num(v)))
	}
	return out
}

type indents struct{ li, ri, fi int32 }

// indents returns the indents at the start and the end of the lines: \lin
// and \rin where the source gives them, \li and \ri for a reader that does
// not know the direction.
func (p *paraProps) indents() indents {
	in := indents{p.li, p.ri, p.fi}
	if p.flags&rtlPara != 0 {
		in.li, in.ri = p.ri, p.li
		if p.linSet {
			in.li = p.lin
		}
		if p.rinSet {
			in.ri = p.rin
		}
	}
	return in
}

func (r *reader) spacing(p *paraProps) *ooxml.Element {
	kv := []string{"before", num(max(p.before, 0)), "after", num(max(p.after, 0))}
	if p.flags&autoBefore != 0 {
		kv = append(kv, "beforeAutospacing", "1")
	}
	if p.flags&autoAfter != 0 {
		kv = append(kv, "afterAutospacing", "1")
	}
	switch {
	case p.line == 0:
		kv = append(kv, "line", "240", "lineRule", "auto")
	case p.flags&lineMult != 0:
		kv = append(kv, "line", num(max(p.line, -p.line)), "lineRule", "auto")
	case p.line < 0:
		kv = append(kv, "line", num(-p.line), "lineRule", "exact")
	default:
		kv = append(kv, "line", num(p.line), "lineRule", "atLeast")
	}
	return r.attrs("spacing", kv...)
}

func (r *reader) framePr(f *frame) *ooxml.Element {
	var kv []string
	vAnchor, wrap := f.vAnchor, f.wrap
	if !f.ySet && f.yAlign == 0 {
		// Word sets a frame with no vertical position at its paragraph, the
		// next one beside it.
		vAnchor, wrap = 1, 0
	}
	if f.w > 0 {
		kv = append(kv, "w", num(f.w))
	}
	if f.h > 0 {
		rule := "atLeast"
		if f.exactH {
			rule = "exact"
		}
		kv = append(kv, "h", num(f.h), "hRule", rule)
	}
	if f.hx > 0 {
		kv = append(kv, "hSpace", num(f.hx))
	}
	if f.hy > 0 {
		kv = append(kv, "vSpace", num(f.hy))
	}
	kv = append(kv, "wrap", [...]string{"around", "notBeside", "none", "tight", "through"}[wrap],
		"hAnchor", [...]string{"text", "margin", "page"}[f.hAnchor], "vAnchor", [...]string{"margin", "text", "page"}[vAnchor])
	if f.xAlign > 0 {
		kv = append(kv, "xAlign", [...]string{"", "left", "center", "right", "inside", "outside"}[f.xAlign])
	} else if f.xSet {
		kv = append(kv, "x", num(f.x))
	}
	if f.yAlign > 0 {
		kv = append(kv, "yAlign", [...]string{"", "top", "center", "bottom", "inside", "outside", "inline"}[f.yAlign])
	} else if f.ySet {
		kv = append(kv, "y", num(f.y))
	}
	if f.dropCap > 0 {
		kv = append(kv, "dropCap", [...]string{"", "drop", "margin"}[min(f.dropCap, 2)], "lines", num(max(int(f.lines), 1)))
	}
	return r.attrs("framePr", kv...)
}
