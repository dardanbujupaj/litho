package rtf

import (
	"cmp"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/numfmt"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/rtf"
)

// font is an entry of the font table.
type font struct {
	name, alt, charset, family string
	pitch                      int
}

// openFont starts an entry of the font table, or a part of one.
func (r *reader) openFont() {
	g := r.group()
	g.text = &strings.Builder{}
	b := g.text
	r.onClose(func() { r.nameFont(b.String()) })
}

// nameFont names the font being read, its name ended by a semicolon.
func (r *reader) nameFont(s string) {
	name, _, _ := strings.Cut(s, ";")
	if name = strings.TrimSpace(name); name == "" || r.font == nil || r.font.name != "" {
		return
	}
	r.font.name = trimScript(name)
}

// trimScript drops the script a font's name ends with ("Arial CE"), which
// names a charset of the font and no font (RTF 1.9.1, Font Table).
func trimScript(name string) string {
	for _, s := range [...]string{" CE", " Cyr", " Greek", " Tur", " Baltic", " (Hebrew)", " (Arabic)", " (Vietnamese)", " (Thai)"} {
		if cut, ok := strings.CutSuffix(name, s); ok && cut != "" {
			return cut
		}
	}
	return name
}

func (r *reader) fontWord(w string, v int) {
	g := r.group()
	switch w {
	case "f":
		if g.text != nil {
			// A table without a group per font.
			r.text.Flush()
			r.nameFont(g.text.String())
			g.text.Reset()
		} else {
			g.text = &strings.Builder{}
		}
		r.font = &font{}
		if _, ok := r.fonts[clamp32(v)]; !ok {
			r.fail(r.mem.Charge(fontCost, "the font table"))
		}
		r.fonts[clamp32(v)] = r.font
		g.charset = r.charset
		return
	case "fcharset":
		if r.font != nil {
			r.font.charset = rtf.FontCharset(v)
			// The name itself is text of the font's charset.
			if r.font.charset != rtf.SymbolCharset && r.font.charset != "" {
				g.charset = r.font.charset
			}
		}
	case "cpg":
		if r.font != nil && r.font.charset == "" {
			r.font.charset = rtf.CodepageCharset(v)
		}
	case "fprq":
		if r.font != nil {
			r.font.pitch = v
		}
	case "fnil", "froman", "fswiss", "fmodern", "fscript", "fdecor", "ftech", "fbidi":
		if r.font != nil && w != "fbidi" {
			r.font.family = map[string]string{"froman": "roman", "fswiss": "swiss", "fmodern": "modern", "fscript": "script", "fdecor": "decorative"}[w]
		}
	}
}

// fontCost is what an entry of the font table costs the memory budget: its
// record and its place in the table.
const fontCost = 256

// fontName returns the name of the font i, "" for one the table lacks.
func (r *reader) fontName(i int32) string {
	if f := r.fonts[i]; f != nil {
		return f.name
	}
	return ""
}

// setFont sets the font the current slot names. Only \f says which font
// the bytes of the text are written in.
func (r *reader) setFont(i int32, main bool) {
	g := r.group()
	c := &g.char
	switch {
	case g.slot >= 0:
		c.fonts[g.slot] = i
	default:
		c.fonts[fontASCII], c.fonts[fontHAnsi] = i, i
		if f := r.fonts[i]; f != nil {
			switch f.charset {
			case "shift_jis", "gbk", "big5", "euc-kr":
				c.fonts[fontEastAsia] = i
			}
		}
	}
	if main {
		g.font = i
	}
}

// textCharset returns the charset of the group's text: that of its font,
// else the document's.
func (r *reader) textCharset(g *group) string {
	if g.charset != "" {
		return g.charset
	}
	if f := r.fonts[g.font]; f != nil && f.charset != "" {
		return f.charset
	}
	return r.charset
}

func (r *reader) colorWord(w string, v int) {
	if r.next < 0 {
		r.next = 0
	}
	c := int32(max(0, min(v, 255))) //nolint:gosec // clamped on the line
	switch w {
	case "red":
		r.next = r.next&0x00FFFF | c<<16
	case "green":
		r.next = r.next&0xFF00FF | c<<8
	case "blue":
		r.next = r.next&0xFFFF00 | c
	}
}

// endColors ends a color at each semicolon: one without a word is the
// automatic color.
func (r *reader) endColors(b []byte) {
	for _, c := range b {
		if c == ';' {
			if r.colors = room(r, r.colors, colorCost, "the color table"); r.err != nil {
				return
			}
			r.colors = append(r.colors, r.next)
			r.next = -1
		}
	}
}

// colorCost is what a color of the table costs the memory budget.
const colorCost = 4

// style is a style of the style sheet, as the formatting it stands for.
type style struct {
	num  int32
	kind string
	name string
	char charProps
	para paraProps
}

// openStyle starts a style: a group of the style sheet.
func (r *reader) openStyle() {
	g := r.group()
	g.dest, g.text = inStyle, &strings.Builder{}
	g.char, g.para, g.slot = r.plain(), r.pard(), -1
	g.font = r.defFont[0]
	r.style = &style{kind: "paragraph"}
	r.onClose(func() {
		s, g := r.style, r.group()
		name, _, _ := strings.Cut(g.text.String(), ";")
		s.name, s.char, s.para = strings.TrimSpace(name), g.char, g.para
		if g.dest != inStyle || s.name == "" && g.para.style == 0 {
			// No style: a destination the reader does not know, or a group
			// of nothing, which would take the place of Normal.
			return
		}
		if err := r.mem.Charge(styleCost, "the style sheet"); err != nil {
			r.fail(err)
			return
		}
		r.styleOrder = append(r.styleOrder, s)
		switch s.kind {
		case "paragraph":
			s.num = g.para.style
			r.styles[s.num] = s
			r.styleIDs[s.num] = r.chunk + "P" + num(s.num)
		case "character":
			r.charStyles[s.num] = r.chunk + "C" + num(s.num)
		}
	})
}

// styleCost is what a style costs the memory budget: its record, its
// identifier and its places in the tables.
const styleCost = 1024

func (r *reader) styleWord(w string, v int) bool {
	if r.group().dest != inStyle {
		return false
	}
	switch w {
	case "ts":
		r.style.kind, r.style.num = "table", clamp32(v)
	case "ds":
		r.style.kind, r.style.num = "section", clamp32(v)
	}
	return true
}

// styleOf returns the style of the number i. For one the style sheet lacks, it
// is the one the layout starts such a paragraph from: Normal, or the default
// formatting in a chunk or a sheet without it.
func (r *reader) styleOf(i int32) *style {
	if !r.web {
		s := r.styles[i]
		if s == nil && r.chunk == "" {
			s = r.styles[0]
		}
		if s != nil {
			return s
		}
	}
	if r.noStyle == nil {
		r.noStyle = &style{char: r.plain(), para: r.pard()}
	}
	return r.noStyle
}

// styleSheet returns the w:styles of the source.
func (r *reader) styleSheet() *ooxml.Element {
	base := style{char: r.plain(), para: r.pard()}
	zero := charProps{fonts: [4]int32{-1, -1, -1, -1}, scale: 100, lang: [3]int32{-1, -1, -1}, shade: noShade, author: -1}
	fonts := make([]string, 0, 8)
	for i, name := range [4]string{"ascii", "hAnsi", "eastAsia", "cs"} {
		f := r.fontName(base.char.fonts[i])
		switch {
		case f == "" && name == "eastAsia":
			continue
		case f == "":
			f = "Times New Roman"
		}
		fonts = append(fonts, name, f)
	}
	zero.fonts = base.char.fonts
	run := append([]*ooxml.Element{r.attrs("rFonts", fonts...)}, r.runProps(&base.char, &zero)...)
	para := r.el("pPrDefault")
	if base.para.flags&widow == 0 {
		para.Children = append(para.Children, r.el("pPr", r.val("widowControl", "0")))
	}
	out := r.el("styles", r.el("docDefaults", r.el("rPrDefault", r.el("rPr", run...)), para))
	if r.chunk != "" {
		// What every paragraph starts from, for a document whose defaults
		// are another's.
		out.Children = append(out.Children, setAttrs(r.el("style", r.val("name", r.chunk),
			r.el("pPr", r.val("widowControl", num(int32(base.para.flags/widow&1))), r.attrs("spacing", "before", "0", "after", "0", "line", "240", "lineRule", "auto")),
			r.el("rPr", run...)), "type", "paragraph", "styleId", r.chunk))
	}
	for _, s := range r.styleOrder {
		var e *ooxml.Element
		switch s.kind {
		case "paragraph":
			e = r.attrs("style", "type", "paragraph", "styleId", r.styleIDs[s.num])
			if s.num == 0 && r.chunk == "" {
				e.Attrs = append(e.Attrs, attr("default", "1"))
			}
			if r.styles[s.num] != s {
				continue // a later style took its number
			}
			p := s.para
			p.list = 0
			if ppr := r.paraElems(&p, &base.para); len(ppr) > 0 {
				e.Children = append(e.Children, r.el("pPr", ppr...))
			}
			if rpr := r.runProps(&s.char, &base.char); len(rpr) > 0 {
				e.Children = append(e.Children, r.el("rPr", slices.DeleteFunc(rpr, func(k *ooxml.Element) bool { return k.Local == "rStyle" })...))
			}
		case "character":
			e = r.attrs("style", "type", "character", "styleId", r.charStyles[s.num])
		default:
			continue
		}
		if r.chunk != "" && s.kind == "paragraph" {
			e.Children = append([]*ooxml.Element{r.val("basedOn", r.chunk)}, e.Children...)
		}
		e.Children = append([]*ooxml.Element{r.val("name", s.name)}, e.Children...)
		out.Children = append(out.Children, e)
	}
	return out
}

// officeFonts are the families Office has beside those a converter's font set
// stands in for: Word draws them, so none takes the place of another.
var officeFonts = map[string]bool{
	"aptos": true, "aptos display": true, "aptos narrow": true, "calibri light": true, "arial black": true, "arial narrow": true, "arial rounded mt bold": true, "arial unicode ms": true, "baskerville old face": true,
	"book antiqua": true, "bookman old style": true, "brush script mt": true, "candara": true, "century": true, "century gothic": true,
	"century schoolbook": true, "comic sans ms": true, "consolas": true, "constantia": true, "corbel": true, "ebrima": true,
	"franklin gothic book": true, "franklin gothic medium": true, "garamond": true, "georgia": true, "gill sans mt": true,
	"goudy old style": true, "impact": true, "lucida console": true, "lucida sans": true, "lucida sans typewriter": true,
	"lucida sans unicode": true, "microsoft sans serif": true, "palatino linotype": true, "perpetua": true, "rockwell": true,
	"segoe ui": true, "sylfaen": true, "tahoma": true, "trebuchet ms": true, "tw cen mt": true, "univers": true, "verdana": true,
	"arial": true, "calibri": true, "cambria": true, "courier": true, "courier new": true, "helvetica": true, "times": true, "times new roman": true,
}

// oldFonts are the families of printers and of older systems Word knows a
// font of its own for, by the start of their names.
var oldFonts = [...]struct{ prefix, font string }{
	{"courier", "Courier New"},
	{"letter gothic", "Courier New"},
	{"monaco", "Courier New"},
	{"cg times", "Times New Roman"},
	{"tms rmn", "Times New Roman"},
	{"times", "Times New Roman"},
	{"new york", "Times New Roman"},
	{"ms serif", "Times New Roman"},
	{"helv", "Arial"},
	{"geneva", "Arial"},
	{"ms sans serif", "Arial"},
	{"arial", "Arial"},
	{"swiss", "Arial"},
}

// substitute returns the font Word draws the text of f in where it does not
// have f, "" for a font it has or one of symbols: the one it knows for the
// name, else Cambria for a serif font, Courier New for a monospaced one and
// Calibri for any other.
//
// # Corpus evidence
//
//   - govdocs/rtf: Word prints Prestige Elite 12cpi (nil), Humanist 53 1 BT
//     (swiss) and Calligrapher (nil) in Calibri, Bookman and Arrus BT (roman)
//     in Cambria, Courier 12cpi, Courier 10cpi and Letter Gothic 12cpi (nil)
//     in Courier New, CG Times and New York in Times New Roman.
func substitute(f *font) string {
	name := strings.ToLower(f.name)
	if officeFonts[name] || f.charset == rtf.SymbolCharset {
		return ""
	}
	for _, o := range oldFonts {
		if strings.HasPrefix(name, o.prefix) {
			return o.font
		}
	}
	switch f.family {
	case "roman":
		return "Cambria"
	case "modern":
		return "Courier New"
	}
	switch f.charset {
	case "shift_jis", "gbk", "big5", "euc-kr":
		// The script decides, not the class.
		return ""
	}
	return "Calibri"
}

// fontTable returns the w:fonts of the source.
func (r *reader) fontTable() *ooxml.Element {
	out := r.el("fonts")
	nums := make([]int32, 0, len(r.fonts))
	for i := range r.fonts {
		nums = append(nums, i)
	}
	slices.Sort(nums)
	seen := map[string]bool{}
	for _, i := range nums {
		f := r.fonts[i]
		if f.name == "" || seen[f.name] {
			continue
		}
		seen[f.name] = true
		e := r.attrs("font", "name", f.name)
		alt := f.alt
		if !officeFonts[strings.ToLower(alt)] {
			// The source's own substitute serves where Word has it.
			alt = cmp.Or(substitute(f), alt)
		}
		if alt != "" {
			e.Children = append(e.Children, r.val("altName", alt))
		}
		if f.charset == rtf.SymbolCharset {
			e.Children = append(e.Children, r.val("charset", "02"))
		}
		if f.family != "" {
			e.Children = append(e.Children, r.val("family", f.family))
		}
		if f.pitch == 1 || f.pitch == 2 {
			e.Children = append(e.Children, r.val("pitch", [...]string{"fixed", "variable"}[f.pitch-1]))
		}
		out.Children = append(out.Children, e)
	}
	return out
}

// language returns the tag of the document's default language.
func (r *reader) language() string { return numfmt.LanguageOfLCID(int(r.defLang[0])) }
