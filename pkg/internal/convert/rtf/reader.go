package rtf

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/rtf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// dest is what the text and the control words of a group are for.
type dest uint8

const (
	// inBody holds the text of the current story.
	inBody dest = iota
	// inSkip holds nothing the document shows.
	inSkip
	// inText gathers its text for the group that opened it.
	inText
	inFonts
	inColors
	inStyles
	inStyle
	inLists
	inOverrides
	inInfo
	inPicture
	inShape
	inDrawing
	inMath
	inForm
	inUnicodePair
	inAuthors
	inLabel
)

// group is what a group restores when it ends (RTF 1.9.1, RTF Syntax).
type group struct {
	dest dest
	// slot is the font \f and \af set, by the direction and the script
	// words before it, -1 for the main fonts.
	slot     int8
	fallback int
	// font is the one the bytes of the text are written in, charset their
	// charset where it is another's.
	font    int32
	charset string
	char    charProps
	para    paraProps
	// text gathers the text of an inText group.
	text *strings.Builder
	// end runs when the group closes, its state still the group's.
	end func()
}

// groupCost is what an open group costs the memory budget: its state.
const groupCost = 640

// authorCost is what an author of revisions costs the memory budget: the
// string, whose bytes are charged as they are read.
const authorCost = 16

// reader reads an RTF source into the parts of a DOCX package.
type reader struct {
	// ctx is the conversion's: the reader does not outlive it.
	ctx  context.Context
	src  io.ReaderAt
	size int64
	lex  *rtf.Lexer
	text rtf.Text
	pkg  *ooxml.Package
	mem  *limits.Budget
	// web reads the source for [HTML]: every element states all of its
	// formatting, and the label of a list's paragraph is text.
	web bool
	// parsed counts the bytes of the source read but for the data of its
	// pictures and of what it skips, at most maxParsed unless zero.
	parsed, maxParsed int64
	// chunk starts the names of the styles of a document read by
	// [OpenChunk], "" for one that stands alone.
	chunk string

	groups []group
	// starts is set between a "{" and what follows it, star after "\*".
	starts, star bool

	charset string
	colors  []int32
	fonts   map[int32]*font
	defFont [4]int32
	defLang [3]int32
	styles  map[int32]*style
	// styleIDs and charStyles name the paragraph and the character styles.
	styleIDs, charStyles map[int32]string
	styleOrder           []*style
	style, noStyle       *style
	lists                lists
	// label is the \pn being read, lastLabel the one before, continued by
	// a paragraph of the same, lastNum its number among those made, and
	// labels how many were made.
	label           *label
	lastLabel       label
	lastNum, labels int
	// ended is set once the document's group closed.
	ended   bool
	authors []string

	doc  docProps
	sect sectProps
	row  rowDef
	// targets are the borders the border words set.
	targets []*border
	// font and next are the font and the color being read.
	font *font
	next int32

	story *story
	// fields are the fields open, innermost last.
	fields []*field
	notes  [2][]*ooxml.Element
	info   map[string]string
	remarks

	shape   *shape
	picture *picture
	form    *form
	math    *math
	drawing *drawing
	backing string

	// media maps the relationships of the pictures to their parts, for
	// [HTML].
	media map[string]string

	marks    map[string]string
	nextMark int
	parts    int
	pictures int

	// body and other charge the elements of the main part and those of the
	// other parts.
	body, other charge
	// runCache and paraCache share the properties of runs and paragraphs
	// formatted alike.
	runCache  map[runKey]*ooxml.Element
	paraCache map[paraKey]*ooxml.Element

	warnings []typeset.Warning
	warned   map[string]bool
	err      error
}

// runKey names the w:rPr of a run, paraKey the w:pPr of a paragraph.
type runKey struct {
	p     charProps
	style int32
}

type paraKey struct {
	p    paraProps
	mark charProps
	// framed is set where the frame is written, which a text box does not.
	framed bool
}

// maxCached caps the properties shared. Not a limit on the source: past it
// a run has properties of its own.
const maxCached = 4096

// charge counts the elements of a part against the memory budget, as an XML
// parse does.
type charge struct {
	text     *office.TextCharge
	elements int64
	charged  int64
}

func newReader(ctx context.Context, src *office.Source) *reader {
	mem := limits.BudgetFrom(ctx)
	r := &reader{
		ctx: ctx, src: src, size: src.Size(), pkg: ooxml.NewPackage(mem), mem: mem,
		lex:     rtf.NewLexer(io.NewSectionReader(src, 0, src.Size())),
		charset: rtf.DefaultCharset, fonts: map[int32]*font{}, defFont: [4]int32{0, 0, -1, -1}, defLang: [3]int32{-1, -1, -1},
		styles: map[int32]*style{}, styleIDs: map[int32]string{}, charStyles: map[int32]string{},
		doc: defaultDoc, sect: defaultSection(), info: map[string]string{}, marks: map[string]string{}, warned: map[string]bool{},
		runCache: map[runKey]*ooxml.Element{}, paraCache: map[paraKey]*ooxml.Element{},
		body: charge{text: office.NewTextCharge(mem)}, other: charge{text: office.NewTextCharge(mem)},
	}
	r.text = rtf.Text{Decode: rtf.Decode, Write: r.write}
	r.story = &story{part: mainPart, charge: &r.body}
	r.groups = []group{{slot: -1, fallback: 1, char: r.plain(), para: r.pard()}}
	return r
}

// plain returns the run properties of a \plain.
func (r *reader) plain() charProps {
	return charProps{fonts: r.defFont, size: 24, sizeCS: 24, scale: 100, lang: r.defLang, shade: noShade, author: -1}
}

// pard returns the paragraph properties of a \pard.
func (r *reader) pard() paraProps {
	p := paraProps{outline: -1, shade: noShade}
	p.set(widow, r.doc.widow)
	return p
}

func (r *reader) group() *group { return &r.groups[len(r.groups)-1] }

// fail records the first error that ends the reading.
func (r *reader) fail(err error) {
	if err != nil && r.err == nil {
		r.err = err
	}
}

// warn records a warning, once per message.
func (r *reader) warn(code warn.Code, effect warn.Effect, msg string) {
	if !r.warned[msg] {
		r.warned[msg] = true
		r.warnings = append(r.warnings, typeset.Warning{Code: code, Effect: effect, Message: msg})
	}
}

// read reads the source to its end.
func (r *reader) read() error {
	var last int64
	for i := 0; ; i++ {
		if i&0xFFF == 0 {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			if err := office.CheckWholeSource(r.parsed, r.maxParsed); err != nil {
				return err //nolint:wrapcheck // the cap's refusal is the reader's
			}
		}
		t, ok, err := r.lex.Next()
		if err != nil {
			return fmt.Errorf("reading the source: %w", err)
		}
		if !ok {
			break
		}
		if d := r.group().dest; t.Kind != rtf.Binary && (t.Kind != rtf.Data || d != inPicture && d != inSkip) {
			r.parsed += r.lex.Offset() - last
		}
		last = r.lex.Offset()
		switch t.Kind {
		case rtf.Open:
			r.open()
		case rtf.Close:
			r.close()
		case rtf.Data:
			r.data(t)
		case rtf.Symbol:
			r.symbol(t)
		case rtf.Word:
			r.word(t)
		case rtf.Binary:
			r.starts, r.star = false, false
			r.binary(t)
		}
		if r.err != nil {
			return r.err
		}
		if r.ended {
			break
		}
	}
	if err := office.CheckWholeSource(r.parsed, r.maxParsed); err != nil {
		return err //nolint:wrapcheck // the cap's refusal is the reader's
	}
	// A source cut short ends its groups.
	for len(r.groups) > 1 && r.err == nil {
		r.close()
	}
	return r.err
}

func (r *reader) open() {
	r.text.Flush()
	r.text.Boundary()
	if len(r.groups) == cap(r.groups) {
		r.fail(r.mem.Charge(int64(len(r.groups))*groupCost, "open RTF groups"))
		if r.err != nil {
			return
		}
	}
	g := *r.group()
	g.end = nil
	if len(r.groups) == 1 {
		// The document's group ends its last paragraph, whose properties
		// are the group's, and the source: nothing after it is read.
		g.end = func() {
			r.finish(true)
			r.ended = true
		}
	}
	r.groups = append(r.groups, g)
	r.starts, r.star, r.targets = true, false, nil
	if g.dest == inPicture {
		r.picture.broken = true
	}
	switch g.dest {
	case inStyles:
		r.openStyle()
	case inFonts:
		r.openFont()
	case inAuthors:
		r.gather(func(s string) {
			if r.authors = room(r, r.authors, authorCost, "authors of revisions"); r.err == nil {
				r.authors = append(r.authors, strings.TrimSuffix(s, ";"))
			}
		})
	case inBody, inSkip, inText, inColors, inStyle, inLists, inOverrides, inInfo, inPicture, inShape, inDrawing, inMath, inForm, inUnicodePair, inLabel:
	}
}

func (r *reader) close() {
	r.text.Flush()
	r.text.Boundary()
	r.starts, r.star, r.targets = false, false, nil
	if len(r.groups) == 1 {
		return
	}
	if end := r.group().end; end != nil {
		end()
	}
	r.groups[len(r.groups)-1] = group{}
	r.groups = r.groups[:len(r.groups)-1]
	if r.group().dest == inPicture {
		r.picture.broken = true
	}
}

// onClose adds what runs when the current group closes, before what was
// set earlier.
func (r *reader) onClose(f func()) {
	g := r.group()
	if first := g.end; first != nil {
		g.end = func() { f(); first() }
		return
	}
	g.end = f
}

// gather collects the group's text for done.
func (r *reader) gather(done func(s string)) {
	g := r.group()
	g.dest, g.text = inText, &strings.Builder{}
	b := g.text
	r.onClose(func() { done(strings.TrimSpace(b.String())) })
}

// skip leaves the group out.
func (r *reader) skip() { r.group().dest = inSkip }

func (r *reader) data(t rtf.Token) {
	r.starts, r.star = false, false
	g := r.group()
	switch g.dest {
	case inSkip:
		return
	case inPicture:
		r.pictureData(t.Bytes, t.At)
		return
	case inColors:
		r.endColors(t.Bytes)
		return
	case inBody, inText, inFonts, inStyles, inStyle, inLists, inOverrides, inInfo, inShape, inDrawing, inMath, inForm, inUnicodePair, inAuthors, inLabel:
	}
	r.text.Bytes(t.Bytes, r.textCharset(g))
}

// write takes text put together, for the destination of the group.
func (r *reader) write(s string) {
	g := r.group()
	switch g.dest {
	case inBody:
		r.addText(s)
	case inText, inStyle, inFonts:
		if g.text != nil {
			r.fail(r.other.text.Add(len(s)))
			g.text.WriteString(s)
		}
	case inMath:
		r.mathText(s)
	case inSkip, inColors, inStyles, inLists, inOverrides, inInfo, inPicture, inShape, inDrawing, inForm, inUnicodePair, inAuthors, inLabel:
	}
}

func (r *reader) symbol(t rtf.Token) {
	if t.Symbol == '*' {
		r.star = r.starts
		return
	}
	r.starts, r.star = false, false
	g := r.group()
	switch t.Symbol {
	case '\\', '{', '}':
		if g.dest != inSkip && g.dest != inPicture {
			r.text.Bytes([]byte{t.Symbol}, r.textCharset(g))
		}
		return
	case '\r', '\n':
		r.text.Boundary() // a \par, which stands for no character
		if g.dest == inBody {
			r.text.Flush()
			r.endPara(false)
		}
		return
	}
	if r.text.Stands("") {
		return
	}
	switch t.Symbol {
	case '~':
		r.text.Character("\u00A0")
	case '_':
		r.text.Character("\u2011")
	case '-':
		r.text.Character("\u00AD")
	}
}

// binary passes over the data of a \bin: a picture's is read where it lies.
func (r *reader) binary(t rtf.Token) {
	if r.group().dest == inPicture {
		r.pictureBinary(t.At, t.At+t.Len)
	}
}

// attr returns the attribute local of a WordprocessingML element, in no
// namespace: the converter reads it as one of the element's.
func attr(local, value string) xml.Attr { return xml.Attr{Name: xml.Name{Local: local}, Value: value} }

// el returns the WordprocessingML element local of kids.
func (r *reader) el(local string, kids ...*ooxml.Element) *ooxml.Element {
	return r.ns(ooxml.NSW, local, kids...)
}

// ns returns the element space:local of kids, counted against the memory
// budget.
func (r *reader) ns(space, local string, kids ...*ooxml.Element) *ooxml.Element {
	c := r.story.charge
	c.elements++
	c.text.Element()
	if c.elements%4096 == 0 {
		const step = 4096 * limits.XMLElementCost
		r.fail(r.mem.Charge(step, "XML trees"))
		c.charged += step
	}
	return &ooxml.Element{Space: space, Local: local, Children: kids}
}

// val returns the element local whose w:val is v.
func (r *reader) val(local, v string) *ooxml.Element { return r.attrs(local, "val", v) }

// attrs returns the element local with attributes kv, names and values in
// turn.
func (r *reader) attrs(local string, kv ...string) *ooxml.Element {
	return setAttrs(r.el(local), kv...)
}

func setAttrs(e *ooxml.Element, kv ...string) *ooxml.Element {
	e.Attrs = make([]xml.Attr, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		e.Attrs = append(e.Attrs, attr(kv[i], kv[i+1]))
	}
	return e
}

// room returns s with room for one more item, charging the memory budget cost
// bytes for each one it grows by, before it does. It leaves a refusal in
// r.err and s as it is.
func room[T any](r *reader, s []T, cost int64, what string) []T {
	if len(s) < cap(s) {
		return s
	}
	n := max(len(s), 8)
	if err := r.mem.ChargeUnits(int64(n), cost, what); err != nil {
		r.fail(err)
		return s
	}
	return append(make([]T, 0, len(s)+n), s...)
}

// hold returns what the elements counted by c hold of the memory budget.
func (r *reader) hold(c *charge) office.TreeHold {
	rest := c.elements % 4096 * limits.XMLElementCost
	r.fail(r.mem.Charge(rest, "XML trees"))
	r.fail(c.text.Settle())
	return c.text.Hold(c.charged + rest + c.text.Charged())
}
