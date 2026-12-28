package html

import (
	"golang.org/x/net/html/atom"
)

// scoped are the elements an end tag inside does not close the formats of
// around them, or inside which the parser follows other rules: SVG and MathML
// (HTML Standard, 13.2.6.5), those that set a marker (13.2.4.3) and those that
// end a scope (13.2.4.2). [openFormats] follows every element in them, and gives
// up when one is closed out of order.
var scoped = map[atom.Atom]bool{
	atom.Svg: true, atom.Math: true, atom.Select: true, atom.Template: true, atom.Object: true, atom.Applet: true, atom.Marquee: true,
}

// innerElement is an element open in one of [scoped].
type innerElement struct {
	name  atom.Atom
	other string
	// ns is svg or math in SVG and MathML, 0 in HTML.
	ns atom.Atom
	// html reports an element of SVG or MathML that holds HTML (13.2.6.5, the
	// integration points).
	html bool
	// kept reports a formatting element that is in the list.
	kept bool
	// scope reports an element that began a scope of [scoped]: base and blocks
	// are what the fields of [openFormats] were before it.
	scope        bool
	base, blocks int
	// started reports a template whose first element was read, table one whose
	// first element is a part of a table: it stands for the table.
	started, table bool
}

// voidTags hold nothing and have no end tag, or are dropped where they are.
var voidTags = map[atom.Atom]bool{
	atom.Area: true, atom.Base: true, atom.Br: true, atom.Col: true, atom.Embed: true, atom.Frame: true, atom.Hr: true, atom.Image: true,
	atom.Img: true, atom.Input: true, atom.Keygen: true, atom.Link: true, atom.Meta: true, atom.Param: true, atom.Source: true,
	atom.Track: true, atom.Wbr: true, atom.Basefont: true, atom.Bgsound: true,
}

// breakouts are the elements that end the SVG or MathML they are in (13.2.6.5).
var breakouts = map[atom.Atom]bool{
	atom.B: true, atom.Big: true, atom.Blockquote: true, atom.Body: true, atom.Br: true, atom.Center: true, atom.Code: true,
	atom.Dd: true, atom.Div: true, atom.Dl: true, atom.Dt: true, atom.Em: true, atom.Embed: true, atom.H1: true, atom.H2: true,
	atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true, atom.Head: true, atom.Hr: true, atom.I: true, atom.Img: true,
	atom.Li: true, atom.Listing: true, atom.Menu: true, atom.Meta: true, atom.Nobr: true, atom.Ol: true, atom.P: true, atom.Pre: true,
	atom.Ruby: true, atom.S: true, atom.Small: true, atom.Span: true, atom.Strong: true, atom.Strike: true, atom.Sub: true,
	atom.Sup: true, atom.Table: true, atom.Tt: true, atom.U: true, atom.Ul: true, atom.Var: true,
}

// tableParts are the elements the parser drops outside a table.
var tableParts = map[atom.Atom]bool{
	atom.Caption: true, atom.Col: true, atom.Colgroup: true, atom.Tbody: true, atom.Thead: true, atom.Tfoot: true, atom.Tr: true, atom.Td: true, atom.Th: true,
}

// leftOpen are elements whose end tag is commonly left out, and closers those
// whose end tag closes them (13.1.2.4).
var (
	leftOpen = map[atom.Atom]bool{
		atom.P: true, atom.Li: true, atom.Dt: true, atom.Dd: true, atom.Tr: true, atom.Td: true, atom.Th: true, atom.Tbody: true,
		atom.Thead: true, atom.Tfoot: true, atom.Colgroup: true, atom.Caption: true,
	}
	closers = map[atom.Atom]bool{
		atom.Table: true, atom.Tr: true, atom.Td: true, atom.Th: true, atom.Ul: true, atom.Ol: true, atom.Dl: true, atom.Div: true,
		atom.Section: true, atom.Article: true, atom.Blockquote: true, atom.Select: true, atom.Template: true, atom.Object: true,
		atom.Applet: true, atom.Marquee: true,
	}
)

// foreign reports whether the innermost element is one of SVG or MathML.
func (o *openFormats) foreign() bool {
	return len(o.inner) > 0 && o.inner[len(o.inner)-1].ns != 0
}

// tag follows t. It reports whether the text of the element t opens is markup
// whatever its name, as it is in SVG and MathML.
func (o *openFormats) tag(t tag) bool {
	if len(o.inner) > maxTreeDepth {
		o.loosen() // the parser stops before it
		return false
	}
	if o.foreign() && !t.end {
		top := &o.inner[len(o.inner)-1]
		math := top.ns == atom.Math && (t.other == "mglyph" || t.other == "malignmark" || t.name == atom.Mglyph || t.name == atom.Malignmark)
		switch {
		case top.html && (!math || top.name == atom.AnnotationXml), top.name == atom.AnnotationXml && t.name == atom.Svg:
			// HTML in SVG or MathML.
		case breakouts[t.name] || t.breaks:
			n := len(o.inner)
			for n > 0 && o.inner[n-1].ns != 0 && !o.inner[n-1].html {
				n--
			}
			o.close(n)
		default:
			if !t.closed {
				o.inner = append(o.inner, foreignElement(t, top.ns))
			}
			return true
		}
	}
	switch {
	case len(o.inner) == 0 && (t.end || !scoped[t.name]):
		switch {
		case !formattingElements[t.name]:
			o.structure(t.name, t.end)
		case t.end:
			o.end(t.name)
		default:
			o.start(t.name, t.raw, parsedNodeCost+t.attrs*parsedAttrCost)
		}
	case t.end:
		o.endInner(t)
	default:
		o.startInner(t)
	}
	return false
}

// foreignElement returns the element t opens in the namespace ns.
func foreignElement(t tag, ns atom.Atom) innerElement {
	e := innerElement{name: t.name, other: t.other, ns: ns}
	switch t.name { //nolint:exhaustive // no other element holds HTML
	case atom.Title, atom.Desc, atom.ForeignObject, atom.Foreignobject:
		e.html = ns == atom.Svg
	case atom.Mi, atom.Mo, atom.Mn, atom.Ms, atom.Mtext:
		e.html = ns == atom.Math
	case atom.AnnotationXml:
		e.html = ns == atom.Math && t.html
	}
	if t.other == "foreignobject" {
		e.html = ns == atom.Svg
	}
	return e
}

// startInner follows the start tag t of HTML in one of [scoped], or of one.
func (o *openFormats) startInner(t tag) {
	e := innerElement{name: t.name, other: t.other}
	inSelect := o.isOpen(atom.Select)
	switch {
	case inSelect && (t.name == atom.Select || t.name == atom.Input || t.name == atom.Keygen || t.name == atom.Textarea):
		o.loosen() // it closes the select
		return
	case inSelect && (t.name == atom.Option || t.name == atom.Optgroup):
		return // the end of the select closes it
	}
	if n := len(o.inner); n > 0 && o.inner[n-1].name == atom.Template && !o.inner[n-1].started {
		top := &o.inner[n-1]
		top.started = true
		switch {
		case t.name == atom.Col:
			o.loosen() // the parser drops what follows
			return
		case tableParts[t.name]:
			top.table = true
			o.cells = append(o.cells, openCell{outer: len(o.list)})
		}
	}
	switch top := o.table(); {
	case t.name == atom.Table && (top != nil && top.cell == 0 || top == nil && o.base > 0 && o.cells[o.base-1].cell == 0), tableParts[t.name] && (top == nil || !o.inTable()):
		// It closes a table, a cell around, or elements still open in the cell.
		o.loosen()
		return
	case scoped[t.name]:
		e.scope, e.base, e.blocks = true, o.base, len(o.blocks)
		o.base = len(o.cells)
		if t.name == atom.Svg || t.name == atom.Math {
			if t.closed {
				o.base = e.base
				return
			}
			e.ns = t.name
		} else {
			o.block(t.name, false)
		}
	case formattingElements[t.name]:
		n := len(o.list)
		o.start(t.name, t.raw, parsedNodeCost+t.attrs*parsedAttrCost)
		e.kept = len(o.list) > n
	default:
		o.structure(t.name, false)
	}
	if !voidTags[t.name] {
		o.inner = append(o.inner, e)
	}
}

// endInner follows the end tag t in one of [scoped].
func (o *openFormats) endInner(t tag) {
	n := len(o.inner) - 1
	if o.inner[n].ns != 0 {
		// It closes an element of the same SVG or MathML, with those in it.
		for ; n >= 0 && o.inner[n].ns != 0; n-- {
			if o.inner[n].name == t.name && o.inner[n].other == t.other {
				o.close(n)
				return
			}
		}
		o.loosen()
		return
	}
	if (t.name == atom.Option || t.name == atom.Optgroup) && o.isOpen(atom.Select) {
		return
	}
	for n > 0 && closers[t.name] && leftOpen[o.inner[n].name] && o.inner[n].name != t.name {
		n--
	}
	e := o.inner[n]
	switch {
	case e.name != t.name || e.other != t.other || e.ns != 0:
		o.loosen()
		return
	case scoped[t.name]:
	case e.kept:
		if i := o.last(t.name); i >= 0 {
			o.remove(i)
		}
	case !formattingElements[t.name]:
		o.structure(t.name, true)
	}
	o.close(n)
}

// inTable reports whether nothing is open in the innermost table but its parts
// and elements closed with them.
func (o *openFormats) inTable() bool {
	n := len(o.inner) - 1
	for n > 0 && leftOpen[o.inner[n].name] {
		n--
	}
	return o.inner[n].name == atom.Table || o.inner[n].table
}

// isOpen reports whether the element name of [scoped] is open.
func (o *openFormats) isOpen(name atom.Atom) bool {
	for i := range o.inner {
		if o.inner[i].name == name && o.inner[i].ns == 0 {
			return true
		}
	}
	return false
}

// close leaves the elements of inner from n on.
func (o *openFormats) close(n int) {
	for i := len(o.inner) - 1; i >= n; i-- {
		e := &o.inner[i]
		if !e.scope {
			continue
		}
		if e.table {
			o.leave(&o.cells[len(o.cells)-1])
			o.cells = o.cells[:len(o.cells)-1]
		}
		o.base, o.blocks = e.base, o.blocks[:min(e.blocks, len(o.blocks))]
	}
	o.inner = o.inner[:n]
}
