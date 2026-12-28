package rtf

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"html"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/symbolfont"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// HTML reads the RTF document src holds and returns it as an HTML document,
// with the files of its pictures and what the reading warned of: the body
// of an email, which prints under the options of a web page. It holds the
// text of the document and its notes in their formatting, its tables, its
// links and its pictures, and neither its pages (their size, headers and
// footers) nor its comments. The label of a list's paragraph is the text the
// source gives for readers without lists. src outlives the files.
func HTML(ctx context.Context, src *office.Source) (string, fs.FS, []typeset.Warning, error) {
	r := newReader(ctx, src)
	before := r.mem.Passing()
	r.web = true
	if err := r.read(); err != nil {
		return "", nil, nil, fmt.Errorf("reading the RTF document: %w", err)
	}
	w := &htmlWriter{r: r, out: webText{r: r}, classes: map[string]string{}, font: r.fontName(r.defFont[fontASCII])}
	w.blocks(r.story.blocks)
	for i, notes := range r.notes {
		for n, note := range notes {
			w.note = noteLabel(i, n+1)
			w.blocks(note.Children)
		}
	}
	if err := cmp.Or(r.err, ctx.Err()); err != nil {
		return "", nil, nil, fmt.Errorf("writing the RTF document as HTML: %w", err)
	}
	var head strings.Builder
	head.WriteString("\uFEFF<!DOCTYPE html><html><head>")
	if t := r.info["title"]; t != "" {
		head.WriteString("<title>" + html.EscapeString(t) + "</title>")
	}
	base := r.plain()
	head.WriteString("<style>" + webStyle + "body{" + w.fontCSS(&base) + "font-size:12pt}")
	for i, css := range w.rules {
		fmt.Fprintf(&head, ".c%d{%s}", i, css)
	}
	head.WriteString("</style></head><body>")
	// The elements are written, and nothing keeps them: what is left is the
	// page, twice until it is in one piece.
	r.mem.Release(r.mem.Passing() - before)
	size := int64(head.Len() + w.out.text.Len() + 32)
	if err := r.mem.Charge(size+int64(w.out.text.Cap()), "the text of the message"); err != nil {
		return "", nil, nil, fmt.Errorf("writing the RTF document as HTML: %w", err)
	}
	page := head.String() + w.out.text.String() + "</body></html>"
	r.mem.Release(int64(w.out.text.Cap()))
	return page, pictureFiles{ctx, r.pkg}, r.warnings, nil
}

// webText is the text of a page being written, charged to the memory budget
// as it grows. Past a refusal, which it leaves with its reader, it takes no
// more.
type webText struct {
	r    *reader
	text strings.Builder
}

func (t *webText) WriteString(s string) {
	if t.r.err != nil {
		return
	}
	if n := t.text.Len() + len(s); n > t.text.Cap() {
		more := max(n, 2*t.text.Cap(), 4096) - t.text.Len()
		if err := t.r.mem.Charge(int64(t.text.Len()+more), "the text of the message"); err != nil {
			t.r.fail(err)
			return
		}
		held := t.text.Cap()
		t.text.Grow(more)
		t.r.mem.Release(int64(held))
	}
	t.text.WriteString(s)
}

// Len returns the length of the text so far.
func (t *webText) Len() int { return t.text.Len() }

// webStyle is the style of the elements an [htmlWriter] writes: a paragraph
// has the spacing and the spaces its source gives it.
const webStyle = `p,h1,h2,h3,h4,h5,h6{margin:0;font-weight:normal;font-size:inherit;white-space:pre-wrap;tab-size:36pt}` +
	`table{border-collapse:collapse;table-layout:fixed}td{padding:0;vertical-align:top}sup,sub{font-size:65%}` +
	`.crop{display:inline-block;overflow:hidden}`

// htmlWriter writes the elements the reader makes as HTML.
type htmlWriter struct {
	r   *reader
	out webText
	// classes names the rules of the style sheet by their declarations, so
	// that a formatting is written once.
	classes map[string]string
	rules   []string
	// fields are the fields open, innermost last, which a paragraph's end
	// does not close.
	fields []webField
	// linked is set while an a element is open.
	linked bool
	// after are the boxes of the open paragraph, written below it.
	after [][]*ooxml.Element
	// note is the number of the note whose first paragraph is next.
	note string
	// font is the font of a run that states none.
	font string
}

// webField is an open field: its instructions, and its link once its result
// started.
type webField struct {
	instr  strings.Builder
	result bool
	href   string
}

// noteLabel is the number of note n of the footnotes, 0, or of the
// endnotes, 1.
func noteLabel(kind, n int) string {
	if kind == 0 {
		return strconv.Itoa(n)
	}
	return "(" + strconv.Itoa(n) + ")"
}

// class returns the class attribute of the declarations css, "" for none.
func (w *htmlWriter) class(css string) string {
	if css == "" {
		return ""
	}
	name, ok := w.classes[css]
	if !ok {
		name = "c" + strconv.Itoa(len(w.rules))
		// The rule, and its place in the table and in the style sheet.
		w.r.fail(w.r.mem.Charge(int64(2*len(css)+128), "the style sheet of the message"))
		w.classes[css] = name
		w.rules = append(w.rules, css)
	}
	return ` class="` + name + `"`
}

// blocks writes paragraphs and tables. Word draws the borders of paragraphs
// that follow one another with the same ones as one box around them.
func (w *htmlWriter) blocks(list []*ooxml.Element) {
	box := ""
	for i, e := range list {
		if i&0xFF == 0 {
			w.r.fail(w.r.ctx.Err())
		}
		if w.r.err != nil {
			return
		}
		css := ""
		if e.Local == "p" {
			css = w.boxCSS(e.Child(ooxml.NSW, "pPr"))
		}
		if css != box {
			if box != "" {
				w.out.WriteString("</div>")
			}
			if css != "" {
				w.out.WriteString("<div" + w.class(css) + ">")
			}
			box = css
		}
		switch e.Local {
		case "p":
			w.paragraph(e)
		case "tbl":
			w.table(e)
		}
	}
	if box != "" {
		w.out.WriteString("</div>")
	}
}

// at returns the attribute local of e, "" for none.
func at(e *ooxml.Element, local string) string {
	v, _ := e.Attr(local) // "" when absent
	return v
}

// relID returns the attribute r:local of e, "" for none.
func relID(e *ooxml.Element, local string) string {
	v, _ := e.AttrNS(ooxml.NSR, local) // "" when absent
	return v
}

// val returns the w:val of the child local of e, "" for none.
func val(e *ooxml.Element, local string) string {
	return at(e.Child(ooxml.NSW, local), "val")
}

// points returns twips, a length the reader wrote, in points.
func points(twips string) string {
	v, _ := strconv.ParseFloat(twips, 64) //nolint:errcheck // written by this package; "" is 0
	return strconv.FormatFloat(v/20, 'f', -1, 64) + "pt"
}

// on reports whether e states the property local as on.
func on(e *ooxml.Element, local string) bool {
	k := e.Child(ooxml.NSW, local)
	return k != nil && at(k, "val") != "0"
}

// borderCSS returns the declaration of the side of a border element.
func borderCSS(side string, e *ooxml.Element) string {
	style := at(e, "val")
	switch style {
	case "", "nil":
		return ""
	case "double", "dotted", "dashed", "inset", "outset":
	case "dashSmallGap", "dotDash", "dotDotDash":
		style = "dashed"
	case "thinThickSmallGap", "thickThinSmallGap", "thinThickThinSmallGap", "thinThickMediumGap", "thickThinMediumGap",
		"thinThickThinMediumGap", "thinThickLargeGap", "thickThinLargeGap", "thinThickThinLargeGap", "triple", "doubleWave":
		style = "double"
	default:
		style = "solid"
	}
	size, _ := strconv.ParseFloat(at(e, "sz"), 64) //nolint:errcheck // written by this package
	if style == "double" {
		size *= 3
	}
	color := "#000"
	if c := at(e, "color"); c != "auto" {
		color = "#" + c
	}
	return "border-" + side + ":" + strconv.FormatFloat(size/8, 'f', -1, 64) + "pt " + style + " " + color + ";"
}

// boxCSS returns the borders of a paragraph and the indents they start from.
func (w *htmlWriter) boxCSS(pr *ooxml.Element) string {
	var css strings.Builder
	for _, side := range [...]string{"top", "left", "bottom", "right"} {
		b := pr.Child(ooxml.NSW, "pBdr").Child(ooxml.NSW, side)
		if d := borderCSS(side, b); d != "" {
			css.WriteString(d + "padding-" + side + ":" + at(b, "space") + "pt;")
		}
	}
	if css.Len() == 0 {
		return ""
	}
	return w.indentCSS(pr) + css.String()
}

func (w *htmlWriter) indentCSS(pr *ooxml.Element) string {
	ind := pr.Child(ooxml.NSW, "ind")
	css := ""
	for _, s := range [...]struct{ attr, prop string }{{"left", "margin-inline-start"}, {"right", "margin-inline-end"}} {
		if v := at(ind, s.attr); v != "" && v != "0" {
			css += s.prop + ":" + points(v) + ";"
		}
	}
	return css
}

// shadeCSS returns the background of a w:shd: its fill, or the color of a
// pattern that leaves none of it.
func shadeCSS(e *ooxml.Element) string {
	c := at(e, "fill")
	if at(e, "val") == "solid" {
		if c = at(e, "color"); c == "auto" {
			c = "000000"
		}
	}
	if c == "" || c == "auto" {
		return ""
	}
	return "background-color:#" + c + ";"
}

// paraCSS returns the formatting of a paragraph.
func (w *htmlWriter) paraCSS(pr *ooxml.Element) string {
	var css strings.Builder
	ind := pr.Child(ooxml.NSW, "ind")
	if pr.Child(ooxml.NSW, "pBdr") == nil || w.boxCSS(pr) == "" {
		css.WriteString(w.indentCSS(pr))
	}
	if v := at(ind, "hanging"); v != "" {
		css.WriteString("text-indent:-" + points(v) + ";")
	} else if v := at(ind, "firstLine"); v != "" && v != "0" {
		css.WriteString("text-indent:" + points(v) + ";")
	}
	if on(pr, "bidi") {
		css.WriteString("direction:rtl;")
	}
	switch val(pr, "jc") {
	case "center":
		css.WriteString("text-align:center;")
	case "right":
		css.WriteString("text-align:end;")
	case "both", "distribute", "lowKashida", "mediumKashida", "highKashida", "thaiDistribute":
		css.WriteString("text-align:justify;")
	}
	sp := pr.Child(ooxml.NSW, "spacing")
	for _, s := range [...]struct{ attr, prop string }{{"before", "margin-top"}, {"after", "margin-bottom"}} {
		switch v := at(sp, s.attr); {
		case at(sp, s.attr+"Autospacing") == "1":
			css.WriteString(s.prop + ":14pt;")
		case v != "" && v != "0":
			css.WriteString(s.prop + ":" + points(v) + ";")
		}
	}
	switch line := at(sp, "line"); {
	case line == "" || line == "0":
	case at(sp, "lineRule") == "exact":
		css.WriteString("line-height:" + points(line) + ";")
	case at(sp, "lineRule") == "atLeast":
		css.WriteString("line-height:max(" + points(line) + ",1.17em);")
	case line != "240":
		v, _ := strconv.ParseFloat(line, 64) //nolint:errcheck // written by this package
		css.WriteString("line-height:" + strconv.FormatFloat(v/240*1.17, 'f', 3, 64) + ";")
	}
	css.WriteString(shadeCSS(pr.Child(ooxml.NSW, "shd")))
	return css.String()
}

// paragraph writes a w:p, and below it the boxes it anchors.
func (w *htmlWriter) paragraph(e *ooxml.Element) {
	pr := e.Child(ooxml.NSW, "pPr")
	tag := "p"
	if v := val(pr, "outlineLvl"); len(v) == 1 && v[0] <= '5' && holdsText([]*ooxml.Element{e}) {
		tag = "h" + string(v[0]+1)
	}
	css := w.paraCSS(pr)
	if on(pr, "pageBreakBefore") {
		css += "break-before:page;"
	}
	outer := w.after
	w.after = nil
	open := "<" + tag + w.class(css) + ">"
	w.out.WriteString(open)
	start := w.out.Len()
	if w.note != "" {
		w.out.WriteString("<sup>" + w.note + "</sup> ")
		w.note = ""
	}
	w.inline(e, "<"+tag+w.class(css+"break-before:page;")+">", "</"+tag+">")
	w.unlink()
	if w.out.Len() == start {
		// An empty paragraph is a line in the font of its mark.
		mark := w.runCSS(pr.Child(ooxml.NSW, "rPr"))
		w.out.WriteString("<span" + w.class(mark) + "><br></span>")
	}
	w.out.WriteString("</" + tag + ">")
	after := w.after
	w.after = outer
	for _, b := range after {
		w.out.WriteString("<div>")
		w.blocks(b)
		w.out.WriteString("</div>")
	}
}

// inline writes the runs under e. again and end start and end the paragraph
// at a page break in it.
func (w *htmlWriter) inline(e *ooxml.Element, again, end string) {
	for _, k := range e.Children {
		switch k.Local {
		case "pPr", "del":
		case "r":
			w.run(k, again, end)
		case "bookmarkStart":
			w.out.WriteString(`<a id="` + html.EscapeString(at(k, "name")) + `"></a>`)
		case "t":
			w.out.WriteString(html.EscapeString(k.Text))
		default:
			w.inline(k, again, end)
		}
	}
}

func (w *htmlWriter) unlink() {
	if w.linked {
		w.out.WriteString("</a>")
		w.linked = false
	}
}

// link opens the a element of the innermost link whose result is written.
func (w *htmlWriter) link() {
	if w.linked {
		return
	}
	for i := len(w.fields) - 1; i >= 0; i-- {
		if h := w.fields[i].href; h != "" {
			w.out.WriteString(`<a href="` + html.EscapeString(h) + `" style="color:inherit;text-decoration:none">`)
			w.linked = true
			return
		}
	}
}

// run writes a w:r.
func (w *htmlWriter) run(e *ooxml.Element, again, end string) {
	pr := e.Child(ooxml.NSW, "rPr")
	if on(pr, "vanish") {
		// The instructions of a field may be hidden, and its marks count.
		pr = nil
		e = &ooxml.Element{Children: slices.DeleteFunc(slices.Clone(e.Children), func(k *ooxml.Element) bool {
			return k.Local != "fldChar" && k.Local != "instrText"
		})}
	}
	span, shut := "", ""
	if css := w.runCSS(pr); css != "" {
		span, shut = "<span"+w.class(css)+">", "</span>"
	}
	switch val(pr, "vertAlign") {
	case "superscript":
		span, shut = span+"<sup>", "</sup>"+shut
	case "subscript":
		span, shut = span+"<sub>", "</sub>"+shut
	}
	font := at(pr.Child(ooxml.NSW, "rFonts"), "ascii")
	if font == "" {
		font = w.font
	}
	open := false
	put := func(s string) {
		if n := len(w.fields); n > 0 && !w.fields[n-1].result {
			return
		}
		if !open {
			w.link()
			w.out.WriteString(span)
			open = true
		}
		w.out.WriteString(s)
	}
	closeSpan := func() {
		if open {
			w.out.WriteString(shut)
			open = false
		}
	}
	for _, k := range e.Children {
		switch k.Local {
		case "rPr", "delText":
		case "t":
			put(w.text(k.Text, font))
		case "instrText":
			if n := len(w.fields); n > 0 {
				w.fields[n-1].instr.WriteString(k.Text)
			}
		case "fldChar":
			closeSpan()
			w.fieldMark(at(k, "fldCharType"))
		case "tab":
			put("\t")
		case "noBreakHyphen":
			put("\u2011")
		case "softHyphen":
			put("\u00AD")
		case "sym":
			put(w.symbol(k))
		case "br", "cr":
			if at(k, "type") != "page" {
				put("<br>")
				continue
			}
			closeSpan()
			w.unlink()
			w.out.WriteString(end + again)
		case "footnoteReference":
			put("<sup>" + noteLabel(0, atoi(at(k, "id"))) + "</sup>")
		case "endnoteReference":
			put("<sup>" + noteLabel(1, atoi(at(k, "id"))) + "</sup>")
		case "drawing", "pict":
			w.drawing(k, put)
		}
	}
	closeSpan()
}

func atoi(s string) int {
	n, _ := strconv.ParseInt(s, 10, 32) //nolint:errcheck // written by this package
	return int(n)                       // fits int: parsed as 32 bits
}

// fieldMark reads the start of a field, of its result, or its end.
func (w *htmlWriter) fieldMark(kind string) {
	n := len(w.fields)
	switch {
	case kind == "begin":
		w.fields = append(w.fields, webField{})
	case n == 0:
	case kind == "separate":
		f := &w.fields[n-1]
		f.result = true
		if f.href = ooxml.HyperlinkTarget(f.instr.String()); f.href != "" {
			w.unlink()
		}
	case kind == "end":
		if w.fields[n-1].href != "" {
			w.unlink()
		}
		w.fields = w.fields[:n-1]
	}
}

// symbol returns a w:sym, a character of a symbol font.
func (w *htmlWriter) symbol(e *ooxml.Element) string {
	code, err := strconv.ParseUint(at(e, "char"), 16, 16)
	if err != nil {
		return ""
	}
	font := at(e, "font")
	return "<span" + w.class(familyCSS(font)) + ">" + w.text(string(rune(code)), font) + "</span>"
}

// text returns s, written in font, as HTML. The codes of a symbol font are
// those of OpenSymbol, which has the characters they stand for where the
// symbol font is not installed, and other fonts most of them.
func (w *htmlWriter) text(s, font string) string {
	if !symbolfont.Recodes(font) {
		return html.EscapeString(s)
	}
	var b strings.Builder
	for _, c := range s {
		if d, ok := symbolfont.Lookup(font, c); ok && c != ' ' {
			c = d
		}
		b.WriteRune(c)
	}
	return "<span" + w.class(familyCSS("OpenSymbol")) + ">" + html.EscapeString(b.String()) + "</span>"
}

// familyCSS returns the font-family of the fonts names, "" for none.
func familyCSS(names ...string) string {
	var list []string
	for _, n := range names {
		n = strings.Map(func(c rune) rune {
			if c < ' ' || strings.ContainsRune(`"\<>`, c) {
				return -1
			}
			return c
		}, n)
		if n != "" && !slices.Contains(list, `"`+n+`"`) {
			list = append(list, `"`+n+`"`)
		}
	}
	if len(list) == 0 {
		return ""
	}
	return "font-family:" + strings.Join(list, ",") + ";"
}

// fontCSS returns the font of the run properties p.
func (w *htmlWriter) fontCSS(p *charProps) string {
	return familyCSS(w.r.fontName(p.fonts[fontASCII]), w.r.fontName(p.fonts[fontEastAsia]))
}

// runCSS returns the formatting of a run, its place above or below the
// line aside.
func (w *htmlWriter) runCSS(pr *ooxml.Element) string {
	if pr == nil {
		return ""
	}
	var css strings.Builder
	lines, lineStyle := "", ""
	for _, k := range pr.Children {
		v := at(k, "val")
		set := v != "0"
		switch k.Local {
		case "rFonts":
			names := []string{at(k, "ascii"), at(k, "eastAsia"), at(k, "cs")}
			css.WriteString(familyCSS(names...))
		case "b":
			if set {
				css.WriteString("font-weight:bold;")
			}
		case "i":
			if set {
				css.WriteString("font-style:italic;")
			}
		case "caps":
			if set {
				css.WriteString("text-transform:uppercase;")
			}
		case "smallCaps":
			if set {
				css.WriteString("font-variant:small-caps;")
			}
		case "strike", "dstrike":
			if set {
				lines += " line-through"
			}
		case "color":
			if v != "auto" {
				css.WriteString("color:#" + v + ";")
			}
		case "spacing":
			css.WriteString("letter-spacing:" + points(v) + ";")
		case "position":
			css.WriteString("vertical-align:" + strconv.FormatFloat(float64(atoi(v))/2, 'f', -1, 64) + "pt;")
		case "sz":
			css.WriteString("font-size:" + strconv.FormatFloat(float64(atoi(v))/2, 'f', -1, 64) + "pt;")
		case "highlight":
			for c, name := range highlights {
				if name == v {
					css.WriteString("background-color:#" + hexColor(c) + ";")
				}
			}
		case "shd":
			css.WriteString(shadeCSS(k))
		case "bdr":
			for _, side := range [...]string{"top", "left", "bottom", "right"} {
				css.WriteString(borderCSS(side, k))
			}
		case "u":
			if v == "none" {
				break
			}
			lines += " underline"
			switch {
			case strings.HasPrefix(v, "wav"):
				lineStyle = " wavy"
			case v == "double":
				lineStyle = " double"
			case strings.HasPrefix(v, "dot"):
				lineStyle = " dotted"
			case strings.HasPrefix(v, "dash"):
				lineStyle = " dashed"
			}
			if c := at(k, "color"); c != "" && c != "auto" {
				lineStyle += " #" + c
			}
		case "rtl":
			if set {
				css.WriteString("direction:rtl;")
			}
		}
	}
	if lines != "" {
		css.WriteString("text-decoration:" + lines[1:] + lineStyle + ";")
	}
	return css.String()
}

// drawing writes the pictures of a drawing through put and keeps the text
// of its boxes for below the paragraph. A drawing of neither is left out.
func (w *htmlWriter) drawing(e *ooxml.Element, put func(string)) {
	found := false
	var walk func(e *ooxml.Element, width, height string)
	walk = func(e *ooxml.Element, width, height string) {
		switch e.Local {
		case "txbxContent":
			w.after = append(w.after, e.Children)
			found = true
			return
		case "blip":
			return
		case "imagedata":
			if src := w.source(relID(e, "id")); src != "" {
				put(`<img src="` + src + `" alt=""` + w.class(width+height) + `>`)
				found = true
			}
			return
		case "inline":
			found = w.picture(e, put) || found
			return
		}
		for d := range strings.SplitSeq(at(e, "style"), ";") {
			if v, ok := strings.CutPrefix(d, "width:"); ok {
				width = "width:" + v + ";"
			} else if v, ok := strings.CutPrefix(d, "height:"); ok {
				height = "height:" + v + ";"
			}
		}
		for _, k := range e.Children {
			walk(k, width, height)
		}
	}
	walk(e, "", "")
	if !found {
		w.r.warn(warn.ContentUnsupported, warn.Omitted, "a drawing in the rich text of the message is left out")
	}
}

// source returns the path of the picture of the relationship id, which no
// two parts share, "" for none.
func (w *htmlWriter) source(id string) string {
	return w.r.media[id]
}

// picture writes the picture of a wp:inline, cut to the part it shows.
func (w *htmlWriter) picture(e *ooxml.Element, put func(string)) bool {
	fill := e.Child(ooxml.NSA, "graphic").Child(ooxml.NSA, "graphicData").Child(ooxml.NSPic, "pic").Child(ooxml.NSPic, "blipFill")
	src := w.source(relID(fill.Child(ooxml.NSA, "blip"), "embed"))
	if src == "" {
		return false
	}
	ext := e.Child(ooxml.NSWP, "extent")
	width, height := float64(atoi(at(ext, "cx")))/12700, float64(atoi(at(ext, "cy")))/12700
	pt := func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + "pt" }
	size := func(w, h float64) string { return "width:" + pt(w) + ";height:" + pt(h) + ";" }
	alt := html.EscapeString(at(e.Child(ooxml.NSWP, "docPr"), "descr"))
	img := func(css string) string { return `<img src="` + src + `" alt="` + alt + `"` + w.class(css) + `>` }
	cut := fill.Child(ooxml.NSA, "srcRect")
	share := func(side string) float64 { return float64(atoi(at(cut, side))) / 100_000 }
	l, t := share("l"), share("t")
	across, down := 1-l-share("r"), 1-t-share("b")
	if cut == nil || across <= 0 || down <= 0 {
		put(img(size(width, height)))
		return true
	}
	whole := size(width/across, height/down)
	put(`<span class="crop" style="` + size(width, height) + `">` +
		img("display:block;max-width:none;"+whole+"margin-left:"+pt(-l*width/across)+";margin-top:"+pt(-t*height/down)+";") + `</span>`)
	return true
}

// table writes a w:tbl.
func (w *htmlWriter) table(e *ooxml.Element) {
	pr := e.Child(ooxml.NSW, "tblPr")
	mar := pr.Child(ooxml.NSW, "tblCellMar")
	total := 0
	var cols strings.Builder
	for _, c := range e.Child(ooxml.NSW, "tblGrid").Children {
		v := at(c, "w")
		total += atoi(v)
		cols.WriteString("<col" + w.class("width:"+points(v)) + ">")
	}
	css := "width:" + points(strconv.Itoa(total)) + ";"
	switch val(pr, "jc") {
	case "center":
		css += "margin-left:auto;margin-right:auto;"
	case "right", "end":
		css += "margin-left:auto;"
	default:
		// w:tblInd places the text of the first cell.
		if v := atoi(at(pr.Child(ooxml.NSW, "tblInd"), "w")) - atoi(at(mar.Child(ooxml.NSW, "left"), "w")); v != 0 {
			css += "margin-left:" + points(strconv.Itoa(v)) + ";"
		}
	}
	w.out.WriteString("<table" + w.class(css) + "><colgroup>" + cols.String() + "</colgroup>")
	pad := ""
	for _, side := range [...]string{"top", "left", "bottom", "right"} {
		if v := at(mar.Child(ooxml.NSW, side), "w"); v != "" && v != "0" {
			pad += "padding-" + side + ":" + points(v) + ";"
		}
	}
	rows := slices.DeleteFunc(slices.Clone(e.Children), func(k *ooxml.Element) bool { return k.Local != "tr" })
	spans := rowSpans(rows)
	for i, row := range rows {
		rpr := row.Child(ooxml.NSW, "trPr")
		css := ""
		if h := at(rpr.Child(ooxml.NSW, "trHeight"), "val"); h != "" {
			css = "height:" + points(h) + ";"
		}
		w.out.WriteString("<tr" + w.class(css) + ">")
		if n := val(rpr, "gridBefore"); n != "" {
			w.out.WriteString(`<td colspan="` + n + `"></td>`)
		}
		at := 0
		for _, cell := range row.Children {
			if cell.Local != "tc" {
				continue
			}
			span := spans[i][at]
			at++
			if span == 0 {
				continue
			}
			w.cell(cell, pad, span)
		}
		w.out.WriteString("</tr>")
	}
	w.out.WriteString("</table>")
}

// rowSpans returns how many rows each cell of rows spans, 0 for a cell that
// goes on the one above it.
func rowSpans(rows []*ooxml.Element) [][]int {
	out := make([][]int, len(rows))
	below := map[int]int{} // the rows the cells going on below span, by column
	for i, row := range slices.Backward(rows) {
		here := map[int]int{}
		col := atoi(val(row.Child(ooxml.NSW, "trPr"), "gridBefore"))
		for _, cell := range row.Children {
			if cell.Local != "tc" {
				continue
			}
			pr := cell.Child(ooxml.NSW, "tcPr")
			span := 1
			switch val(pr, "vMerge") {
			case "continue":
				if i > 0 {
					here[col], span = below[col]+1, 0
				}
			case "restart":
				span += below[col]
			}
			out[i] = append(out[i], span)
			col += max(atoi(val(pr, "gridSpan")), 1)
		}
		below = here
	}
	return out
}

// cell writes a w:tc that spans rows rows. pad is the padding of the table's
// cells.
func (w *htmlWriter) cell(e *ooxml.Element, pad string, rows int) {
	pr := e.Child(ooxml.NSW, "tcPr")
	css := pad
	for _, m := range pr.Child(ooxml.NSW, "tcMar").Kids() {
		css += "padding-" + m.Local + ":" + points(at(m, "w")) + ";"
	}
	for _, b := range pr.Child(ooxml.NSW, "tcBorders").Kids() {
		if slices.Contains(sideNames[:4], b.Local) {
			css += borderCSS(b.Local, b)
		}
	}
	css += shadeCSS(pr.Child(ooxml.NSW, "shd"))
	switch val(pr, "vAlign") {
	case "center":
		css += "vertical-align:middle;"
	case "bottom":
		css += "vertical-align:bottom;"
	}
	w.out.WriteString("<td" + w.class(css))
	if n := val(pr, "gridSpan"); n != "" {
		w.out.WriteString(` colspan="` + n + `"`)
	}
	if rows > 1 {
		w.out.WriteString(` rowspan="` + strconv.Itoa(rows) + `"`)
	}
	w.out.WriteString(">")
	w.blocks(e.Children)
	w.out.WriteString("</td>")
}

// pictureFiles are the pictures of an RTF source, by the names of their
// parts.
type pictureFiles struct {
	ctx context.Context //nolint:containedctx // fs.FS takes none; lives for one conversion
	pkg *ooxml.Package
}

// Open opens a picture.
func (p pictureFiles) Open(name string) (fs.File, error) {
	data, err := p.pkg.Read(p.ctx, name)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return &pictureFile{Reader: bytes.NewReader(data), name: name}, nil
}

// pictureFile is an open picture.
type pictureFile struct {
	*bytes.Reader
	name string
}

func (f *pictureFile) Close() error               { return nil }
func (f *pictureFile) Stat() (fs.FileInfo, error) { return f, nil }
func (f *pictureFile) Name() string               { return f.name }
func (f *pictureFile) Mode() fs.FileMode          { return 0o444 }
func (f *pictureFile) ModTime() time.Time         { return time.Time{} }
func (f *pictureFile) IsDir() bool                { return false }
func (f *pictureFile) Sys() any                   { return nil }
