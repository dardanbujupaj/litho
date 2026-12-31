package rtf

import (
	"cmp"
	"encoding/xml"
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// story is a flow of paragraphs and tables being read: the body, a header,
// a note, the text of a shape.
type story struct {
	// part is the part whose relationships the story's pictures use.
	part   string
	charge *charge
	blocks []*ooxml.Element
	// tables are the tables open, by nesting.
	tables []*table
	// kids are the children of the paragraph open, its runs but the last;
	// begun is set once the paragraph holds anything.
	kids  []*ooxml.Element
	begun bool
	run   run
	// kids from pnfrom to pntext are the text of the paragraph's label.
	pnfrom, pntext int
	// noteRef is set by the \chftn of a note still to come.
	noteRef bool
	// endnote marks the note of an endnote.
	endnote bool
	kind    storyKind
	parent  *story
}

type storyKind uint8

const (
	bodyStory storyKind = iota
	noteStory
	boxStory
	marginStory
	remarkStory
)

// run is the run being read.
type run struct {
	props charProps
	// code marks the text of a field's instructions.
	code bool
	text []byte
	kids []*ooxml.Element
}

// push starts a story, which the group's end finishes: done takes its
// blocks.
func (r *reader) push(s *story, done func(blocks []*ooxml.Element)) {
	r.text.Flush()
	s.parent = r.story
	if s.part == "" {
		s.part = r.story.part
	}
	if s.charge == nil {
		s.charge = r.story.charge
	}
	fields, last, lastNum := r.fields, r.lastLabel, r.lastNum
	r.story, r.fields = s, nil
	g := r.group()
	g.dest, g.para = inBody, r.pard()
	r.onClose(func() {
		r.finish(true)
		blocks := s.blocks
		r.story, r.fields = s.parent, fields
		// The paragraphs of another story end no list of this one.
		r.lastLabel, r.lastNum = last, lastNum
		done(blocks)
	})
}

// finish ends the story's open paragraph and tables. A story ends with a
// paragraph: after is set for one that must hold at least one.
func (r *reader) finish(after bool) {
	s := r.story
	for len(r.fields) > 0 {
		r.endField(r.fields[len(r.fields)-1])
	}
	if s.begun {
		r.endPara(false)
	}
	r.level(0)
	if after && len(s.blocks) == 0 || len(s.blocks) > 0 && s.blocks[len(s.blocks)-1].Local == "tbl" {
		r.endPara(false)
	}
}

// addText adds text to the open paragraph. A tab and a line's end, which a
// source may write as \'09, \'0d and \'0a, are what \tab and \par are.
func (r *reader) addText(s string) {
	if n := len(r.fields); n > 0 {
		switch f := r.fields[n-1]; {
		case f.code && len(f.text)+len(s) <= maxSymbolCode:
			f.text += s
		case f.result && strings.TrimSpace(s) != "":
			f.shown = true
		}
	}
	for s != "" {
		i := strings.IndexFunc(s, func(c rune) bool { return c < ' ' })
		if i < 0 {
			i = len(s)
		}
		if i > 0 {
			b := r.runFor()
			b.text = append(b.text, s[:i]...)
		}
		if i == len(s) {
			return
		}
		switch s[i] {
		case '\t':
			r.addElem(r.el("tab"))
		case '\r', '\n':
			r.endPara(false)
		}
		s = s[i+1:]
	}
}

// addElem adds an element to the open run.
func (r *reader) addElem(e *ooxml.Element) {
	b := r.runFor()
	r.endText(b)
	b.kids = append(b.kids, e)
}

// runFor returns the run that takes content formatted as the group now is,
// the open one or a new one.
func (r *reader) runFor() *run {
	s := r.story
	s.begun = true
	code := len(r.fields) > 0 && r.fields[len(r.fields)-1].code
	if b := &s.run; len(b.text)+len(b.kids) > 0 && b.code == code && b.props == r.group().char {
		return b
	}
	r.endRun()
	s.run.props, s.run.code = r.group().char, code
	return &s.run
}

// preserve is the attribute of a w:t that keeps its spaces, which every one
// here does. No element writes its attributes once made.
var preserve = []xml.Attr{{Name: xml.Name{Space: "http://www.w3.org/XML/1998/namespace", Local: "space"}, Value: "preserve"}}

// endText turns the text of b into an element.
func (r *reader) endText(b *run) {
	if len(b.text) == 0 {
		return
	}
	local := "t"
	switch {
	case b.code:
		local = "instrText"
	case b.props.flags&deleted != 0:
		local = "delText"
	}
	e := r.el(local)
	e.Text, e.Attrs = string(b.text), preserve
	r.fail(r.story.charge.text.Add(len(e.Text)))
	b.text = b.text[:0]
	b.kids = append(b.kids, e)
}

// endRun closes the open run.
func (r *reader) endRun() {
	s := r.story
	b := &s.run
	r.endText(b)
	if len(b.kids) == 0 {
		return
	}
	var kids []*ooxml.Element
	if pr := r.runPr(&b.props); pr != nil {
		kids = append(make([]*ooxml.Element, 0, 1+len(b.kids)), pr)
	}
	e := r.el("r", append(kids, b.kids...)...)
	b.kids = b.kids[:0]
	s.kids = append(s.kids, r.revised(&b.props, e))
}

// revised wraps a run in the revision that inserted or deleted it.
func (r *reader) revised(p *charProps, e *ooxml.Element) *ooxml.Element {
	for _, v := range [...]struct {
		flag  uint32
		local string
	}{{deleted, "del"}, {inserted, "ins"}} {
		if p.flags&v.flag != 0 {
			k := r.attrs(v.local, "author", r.author(p.author))
			k.Children = []*ooxml.Element{e}
			e = k
		}
	}
	return e
}

func (r *reader) author(i int32) string {
	if i >= 0 && int(i) < len(r.authors) {
		return r.authors[i]
	}
	return "Unknown"
}

// addPara adds an element beside the runs of the open paragraph.
func (r *reader) addPara(e *ooxml.Element) {
	r.endRun()
	r.story.begun = true
	r.story.kids = append(r.story.kids, e)
}

// runPr returns the w:rPr of a run of properties p, shared by the runs
// formatted alike in paragraphs of one style, nil for none.
func (r *reader) runPr(p *charProps) *ooxml.Element {
	style := r.group().para.style
	key := runKey{p: *p, style: style}
	key.p.flags &^= inserted | deleted
	key.p.author = -1
	if e, ok := r.runCache[key]; ok {
		return e
	}
	base := r.styleOf(style)
	var e *ooxml.Element
	if kids := r.runProps(p, &base.char); len(kids) > 0 {
		e = r.el("rPr", kids...)
	}
	if len(r.runCache) < maxCached {
		r.runCache[key] = e
	}
	return e
}

// paraPr returns the w:pPr of a paragraph of properties p and mark
// formatted as mark.
func (r *reader) paraPr(p *paraProps, mark *charProps) *ooxml.Element {
	key := paraKey{p: *p, mark: *mark, framed: p.frame.on && r.story.kind != boxStory}
	key.p.tabKind, key.p.tabLeader = 0, 0
	if e, ok := r.paraCache[key]; ok {
		return e
	}
	base := r.styleOf(p.style)
	kids := r.paraElems(p, &base.para)
	if id := cmp.Or(r.styleIDs[p.style], r.chunk); id != "" {
		kids = append([]*ooxml.Element{r.val("pStyle", id)}, kids...)
	}
	rpr := r.runProps(mark, &base.char)
	for _, v := range [...]struct {
		flag  uint32
		local string
	}{{inserted, "ins"}, {deleted, "del"}} {
		if mark.flags&v.flag != 0 {
			rpr = append(rpr, r.attrs(v.local, "author", r.author(mark.author)))
		}
	}
	if len(rpr) > 0 {
		kids = append(kids, r.el("rPr", rpr...))
	}
	var e *ooxml.Element
	if len(kids) > 0 {
		e = r.el("pPr", kids...)
	}
	if len(r.paraCache) < maxCached {
		r.paraCache[key] = e
	}
	return e
}

// endPara ends the open paragraph, an empty one when nothing began it.
// section makes it the last of the section.
func (r *reader) endPara(section bool) {
	r.endRun()
	s, g := r.story, r.group()
	ppr := r.paraPr(&g.para, &g.char)
	if section {
		var kids []*ooxml.Element
		if ppr != nil {
			kids = slices.Clone(ppr.Children)
		}
		ppr = r.el("pPr", append(kids, r.sectPr())...)
	}
	kids := make([]*ooxml.Element, 0, 1+len(s.kids))
	if ppr != nil {
		kids = append(kids, ppr)
	}
	e := r.el("p", append(kids, s.kids...)...)
	clear(s.kids)
	s.kids, s.begun, s.pnfrom, s.pntext = s.kids[:0], false, 0, 0
	if g.para.list == 0 {
		r.lastLabel = label{}
	}
	r.level(r.nesting())
	r.place(e)
}

// nesting returns how many tables the paragraph being read is in.
func (r *reader) nesting() int {
	p := &r.group().para
	if p.flags&inTable == 0 {
		return 0
	}
	return max(int(p.nest), 1)
}

// place adds a block at the open level.
func (r *reader) place(e *ooxml.Element) {
	s := r.story
	if n := len(s.tables); n > 0 {
		s.tables[n-1].cell = append(s.tables[n-1].cell, e)
		return
	}
	s.blocks = append(s.blocks, e)
}

// mark is a bookmark's place, at its start or its end.
func (r *reader) mark(name string, start bool) {
	if name == "" || r.group().dest == inSkip {
		return
	}
	id, ok := r.marks[name]
	if !ok {
		if !start {
			return
		}
		r.nextMark++
		id = strconv.Itoa(r.nextMark)
		r.marks[name] = id
	}
	if start {
		r.addMark(r.attrs("bookmarkStart", "id", id, "name", name))
	} else {
		r.addMark(r.attrs("bookmarkEnd", "id", id))
	}
}

// addMark adds an element that shows nothing: it begins no paragraph.
func (r *reader) addMark(e *ooxml.Element) {
	r.endRun()
	r.story.kids = append(r.story.kids, e)
}
