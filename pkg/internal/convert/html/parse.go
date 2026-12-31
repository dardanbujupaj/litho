package html

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// What the parser's tree takes while it is made: parsedTagCost for each tag and
// comment of the source, its node and the text after it, and parsedNodeCost and
// parsedAttrCost for each element the parser makes again and for each attribute
// of it.
const (
	parsedTagCost  = 256
	parsedNodeCost = 112
	parsedAttrCost = 48
)

// parseWithin parses src with parse when the conversion's budget has room for
// the tree it makes ([parsedCost]). It fails with [ErrTooDeep] past the
// parser's own nesting.
func parseWithin[T any](ctx context.Context, src string, parse func(io.Reader) (T, error)) (T, error) {
	mem := limits.BudgetFrom(ctx)
	cost := parsedCost(src, mem.Limits().MaxConvertMemoryBytes)
	if err := mem.Charge(cost, "the document tree"); err != nil {
		var none T
		return none, err
	}
	defer mem.Release(cost)
	tree, err := parse(strings.NewReader(src))
	if err != nil {
		// A strings.Reader never fails, so the parser fails only on its
		// own nesting cap.
		return tree, fmt.Errorf("%w: %w", ErrTooDeep, err)
	}
	return tree, nil
}

// parsedCost returns an upper bound of what the tree the parser makes of src
// takes, or one past room as soon as it passes it.
//
// A tree grows past its source when formatting elements stay open: a <b> left
// open in a paragraph is made again in each one that follows (HTML Standard,
// 13.2.4.3, reconstruct the active formatting elements), so a few hundred of
// them make a few hundred elements for each tag. parsedCost counts at each tag
// those that may be open: more of them than the parser may keep, never fewer.
// The count of an honest document stays well below what its tree is charged once
// parsed ([elementCost]).
func parsedCost(src string, room int64) int64 {
	var (
		z    = dom.NewTokenizer(strings.NewReader(src))
		open openFormats
		cost int64 = parsedTagCost // the text before the first tag
		read int
	)
	for cost <= room && !open.loose {
		// As the parser sets it, by the element it is in.
		z.AllowCDATA(open.foreign())
		tt := z.Next()
		read += len(z.Raw())
		if tt == dom.ErrorToken {
			return cost
		}
		if tt == dom.CommentToken {
			cost += parsedTagCost
			if len(open.inner) > 0 && bytes.HasPrefix(z.Raw(), []byte("<![CDATA[")) {
				// Text where the parser closed the element of HTML before it.
				open.loosen()
			}
		}
		if tt != dom.StartTagToken && tt != dom.EndTagToken && tt != dom.SelfClosingTagToken {
			continue
		}
		// The tag as written is cut from src: the tokenizer lowers the names
		// of its own copy in place.
		t := tag{end: tt == dom.EndTagToken, closed: tt == dom.SelfClosingTagToken, raw: src[read-len(z.Raw()) : read]}
		name, more := z.TagName()
		if t.name = atom.Lookup(name); t.name == 0 {
			t.other = string(name)
		}
		for more {
			var key, val []byte
			key, val, more = z.TagAttr()
			t.attrs++
			switch string(key) {
			case "color", "face", "size":
				t.breaks = t.breaks || t.name == atom.Font
			case "encoding":
				t.html = strings.EqualFold(string(val), "text/html") || strings.EqualFold(string(val), "application/xhtml+xml")
			}
		}
		cost += parsedTagCost + t.attrs*parsedAttrCost
		if !isFormatting(t.name) {
			cost += open.cost
		}
		if open.tag(t) {
			z.NextIsNotRawText()
		}
		cost += open.remade
		open.remade = 0
		if open.loose {
			cost += open.cost
		}
	}
	return open.rest(src[min(read, len(src)):], cost, room)
}

// tag is a tag of the source.
type tag struct {
	name atom.Atom
	// other is the name of a tag that name is 0 for.
	other string
	// end reports an end tag, closed a start tag that ends with a slash.
	end, closed bool
	// raw is the tag as written, a slice of the source.
	raw   string
	attrs int64
	// breaks reports a <font> that leaves SVG and MathML ([breakouts]), html
	// an <annotation-xml> that holds HTML.
	breaks, html bool
}

// atomOf returns the atom of the name raw, a tag as written, starts with.
func atomOf(raw []byte) atom.Atom {
	raw = bytes.TrimLeft(raw, "</")
	var name [16]byte
	n := 0
	for n < len(raw) && n < len(name) && !isTagEnd(raw[n]) {
		c := raw[n]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		name[n] = c
		n++
	}
	return atom.Lookup(name[:n])
}

// isTagEnd reports whether c ends the name of a tag (13.2.5.8).
func isTagEnd(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' || c == '/' || c == '>'
}

// rest returns cost with what the tags of src take, the source left once the
// elements are no longer followed. The parser may be in the text of an element
// or not, so every "<" before a letter counts as a tag, wherever it is, and
// every format as one that stays open.
func (o *openFormats) rest(src string, cost, room int64) int64 {
	// Reading a tag to its end again for each "<" in it is bounded by the
	// source; past that, a tag counts the most attributes the source can hold.
	steps := 4 * len(src)
	// end is where the last name read ends. The name of a "<" inside that one
	// ends there too, so the search for an end goes on from end, not from the
	// "<": the time stays linear in a long name full of "<".
	end := 0
	for i := strings.IndexByte(src, '<'); i >= 0 && cost <= room; {
		name := strings.TrimPrefix(src[i+1:], "/")
		if name != "" && (name[0] == '!' || name[0] == '?') || name != src[i+1:] {
			cost += parsedTagCost
		}
		if name != "" && ('a' <= name[0]|0x20 && name[0]|0x20 <= 'z') {
			at := len(src) - len(name)
			end = max(end, at)
			for end < len(src) && !isTagEnd(src[end]) {
				end++
			}
			n, attrs := scanTag(name, end-at, steps)
			steps -= n
			cost += parsedTagCost + attrs*parsedAttrCost + o.cost
			switch a := atomOf([]byte(name[:min(n, 16)])); {
			case !isFormatting(a):
			case src[i+1] == '/':
				o.end(a)
			default:
				o.start(a, name[:n], parsedNodeCost+attrs*parsedAttrCost)
			}
			cost += o.remade
			o.remade = 0
		}
		next := strings.IndexByte(src[i+1:], '<')
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return cost
}

// scanTag returns the length of the tag s starts with, from its name of n
// bytes to its ">", and at least as many attributes as it has (13.2.5.32 to
// 13.2.5.40). Past steps bytes it stops and counts those the rest of s can
// hold.
func scanTag(s string, n, steps int) (length int, attrs int64) {
	value := false
	for ; n < len(s) && s[n] != '>'; n++ {
		if n >= steps {
			return n, attrs + int64(len(s)-n)
		}
		switch c := s[n]; {
		case isTagEnd(c):
		case c == '=' && !value:
			value = true
			continue
		case value && (c == '"' || c == '\''):
			q := strings.IndexByte(s[n+1:], c)
			if q < 0 {
				return len(s), attrs
			}
			n += 1 + q
		default:
			attrs++
			for n+1 < len(s) && !isTagEnd(s[n+1]) && (value || s[n+1] != '=') {
				n++
			}
		}
		value = value && isTagEnd(s[n]) && s[n] != '/'
	}
	return n, attrs
}

// isFormatting reports an element the parser makes again (HTML Standard,
// 13.2.4.2, formatting).
func isFormatting(a atom.Atom) bool {
	switch a { //nolint:exhaustive // the parser makes no other again
	case atom.A, atom.B, atom.Big, atom.Code, atom.Em, atom.Font, atom.I, atom.Nobr, atom.S, atom.Small, atom.Strike, atom.Strong, atom.Tt, atom.U:
		return true
	}
	return false
}

// isInline reports an element common in text that is no block (13.2.4.2,
// special) or holds nothing.
func isInline(a atom.Atom) bool {
	switch a { //nolint:exhaustive // every other element is a block or rare in text
	case atom.Br, atom.Hr, atom.Img, atom.Input, atom.Label, atom.Span, atom.Sub, atom.Sup, atom.Wbr:
		return true
	}
	return false
}

// openFormats are the formatting elements the parser may keep active.
type openFormats struct {
	list []openFormat
	// first is the first of list the parser may make again, those of the cell
	// it is in, and cost what making them takes.
	first int
	cost  int64
	// remade is what the tags read since it was last counted made again
	// ([openFormats.adopt]).
	remade int64
	// dropped counts the formats of a name [openFormats.drop] noted.
	dropped map[atom.Atom]int
	// cells are the tables open, the innermost last.
	cells []openCell
	// blocks are the elements open that are no formats, the innermost last. An
	// element the parser closes on its own may stay in it.
	blocks []atom.Atom
	// inner are the elements open from the outermost of [scoped] on, the
	// innermost last, empty outside one. base is how many cells were open when
	// the innermost of [scoped] started: those tables are out of reach in it.
	inner []innerElement
	base  int
	// loose reports elements closed out of order in one of [scoped]: every
	// format of list counts from there on, and no end tag closes one.
	loose bool
}

// openFormat is one formatting element: its tag as written, and what making it
// again takes.
type openFormat struct {
	name atom.Atom
	raw  string
	cost int64
	// blocks is how many blocks were open when it started.
	blocks int
}

// openCell is an open table, outer the formats open before it, which no end tag
// in it closes. When cell is set, the parser is in that cell of
// it, or in its caption, which keeps the formats before first and their cost from being made again
// and takes those opened in it with it (13.2.4.3, the markers).
type openCell struct {
	outer int
	cell  atom.Atom
	first int
	cost  int64
	// group is the row group open in the table, 0 for none.
	group atom.Atom
}

// start opens the formatting element name of the tag raw. The parser keeps
// three alike (13.2.4.3, the Noah's Ark clause) and one a.
func (o *openFormats) start(name atom.Atom, raw string, cost int64) {
	switch {
	case name == atom.A && len(o.inner) == 0:
		o.end(name)
	case name == atom.A || name == atom.Nobr:
		if i := o.last(name); i >= 0 {
			o.adopt(i)
		}
	}
	alike, earliest := 0, 0
	for i := len(o.list) - 1; i >= o.first; i-- {
		if o.list[i].raw == raw {
			alike, earliest = alike+1, i
		}
	}
	if alike >= 3 {
		o.remove(earliest)
		o.drop(name)
	}
	// Past the parser's nesting, it fails when it makes them again.
	if len(o.list)-o.first < maxTreeDepth {
		o.list = append(o.list, openFormat{name: name, raw: raw, cost: cost, blocks: len(o.blocks)})
		o.cost += cost
	}
}

// adoptedBlocks is how many blocks deep an end tag moves a formatting element
// before the parser stops (13.2.6.4.7, the adoption agency algorithm); a deeper
// one stays active.
const adoptedBlocks = 8

// adoptedFormats is how many formats between the one closed and the block the
// parser moves with it, the others no longer active (the same, step 13.5).
const adoptedFormats = 3

// end closes the last formatting element name.
func (o *openFormats) end(name atom.Atom) {
	i := o.last(name)
	if i < 0 {
		return
	}
	o.adopt(i)
	if o.dropped[name] > 0 {
		o.dropped[name]--
		return
	}
	if !o.loose && len(o.blocks)-o.list[i].blocks < adoptedBlocks {
		o.remove(i)
	}
}

// last returns the index of the last formatting element name an end tag closes,
// or -1.
func (o *openFormats) last(name atom.Atom) int {
	first := o.first
	if top := o.table(); top != nil && top.cell == 0 {
		first = top.outer
	}
	for i := len(o.list) - 1; i >= first; i-- {
		if o.list[i].name == name {
			return i
		}
	}
	return -1
}

// adopt counts what the parser makes again as the format at i of list is closed
// before one opened after it, or in a block opened after it: the formats open
// once for each block it moves the format into, and once more after it.
func (o *openFormats) adopt(i int) {
	blocks := adoptedBlocks
	if !o.loose {
		blocks = max(min(len(o.blocks)-o.list[i].blocks, adoptedBlocks), 0)
	}
	if blocks > 0 || i < len(o.list)-1 {
		o.remade += int64(blocks+1) * o.cost
	}
	if blocks > 0 && len(o.list)-i > adoptedFormats {
		for _, f := range o.list[i+1:] {
			o.drop(f.name)
		}
	}
}

// drop notes that a formatting element name is no longer active, though it may
// still be open: the next end tag may close it, and no active one.
func (o *openFormats) drop(name atom.Atom) {
	if o.dropped == nil {
		o.dropped = map[atom.Atom]int{}
	}
	o.dropped[name]++
}

// remove takes the format at i out of list.
func (o *openFormats) remove(i int) {
	o.cost -= o.list[i].cost
	o.list = slices.Delete(o.list, i, i+1)
}

// block opens or closes the element name, which is no format.
func (o *openFormats) block(name atom.Atom, end bool) {
	if !end {
		o.blocks = append(o.blocks, name)
		return
	}
	for i := len(o.blocks) - 1; i >= max(len(o.blocks)-maxTreeDepth, 0); i-- {
		if o.blocks[i] != name {
			continue
		}
		o.blocks = slices.Delete(o.blocks, i, i+1)
		for k := range o.list {
			if o.list[k].blocks > i {
				o.list[k].blocks--
			}
		}
		return
	}
}

// structure follows the tables and their cells.
func (o *openFormats) structure(name atom.Atom, end bool) {
	if !isInline(name) {
		o.block(name, end)
	}
	top := o.table()
	switch name { //nolint:exhaustive // no other element holds formats back
	case atom.Table:
		switch {
		case !end && (top == nil || top.cell != 0):
			o.cells = append(o.cells, openCell{outer: len(o.list)})
		case !end:
			o.leave(top)
			top.group = 0
		case top != nil:
			o.leave(top)
			o.cells = o.cells[:len(o.cells)-1]
		}
	case atom.Td, atom.Th, atom.Caption:
		// The parser drops a <th> in a caption.
		if top == nil || end && top.cell != name || name == atom.Th && top.cell == atom.Caption {
			return
		}
		o.leave(top)
		if end {
			return
		}
		top.cell, top.first, top.cost = name, o.first, o.cost
		o.first, o.cost = len(o.list), 0
		if name == atom.Caption {
			top.group = 0
		} else {
			top.group = cmp.Or(top.group, atom.Tbody)
		}
	case atom.Tr:
		// The end of a row means nothing in a caption.
		if top != nil && (!end || top.cell != atom.Caption) {
			o.leave(top)
			top.group = cmp.Or(top.group, atom.Tbody)
		}
	case atom.Tbody, atom.Thead, atom.Tfoot:
		switch {
		case top == nil:
		case !end:
			o.leave(top)
			top.group = name
		case top.group == name:
			// The end of another group is dropped.
			o.leave(top)
			top.group = 0
		}
	case atom.Col, atom.Colgroup:
		if top != nil && !end {
			o.leave(top)
			top.group = 0
		}
	}
}

// table returns the innermost table open, nil outside one.
func (o *openFormats) table() *openCell {
	if len(o.cells) <= o.base {
		return nil
	}
	return &o.cells[len(o.cells)-1]
}

// leave closes the cell of c, when the parser is in one, and the formats opened
// in it.
func (o *openFormats) leave(c *openCell) {
	if c.cell == 0 {
		return
	}
	o.list = o.list[:o.first]
	o.first, o.cost, c.cell = c.first, c.cost, 0
}

// loosen counts every format open from now on.
func (o *openFormats) loosen() {
	o.loose, o.first, o.cost, o.inner = true, 0, 0, nil
	for i := range o.list {
		o.cost += o.list[i].cost
	}
}
