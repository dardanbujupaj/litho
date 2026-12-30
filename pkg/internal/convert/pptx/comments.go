package pptx

import (
	"slices"
	"strconv"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/convert/slides"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The parts and namespaces of a slide's comments: the comments of
// ECMA-376 Part 1, 19.4 with their authors (19.4.3), PowerPoint 2013's
// threading of them (p15:threadingInfo), and the modern comments of
// PowerPoint 365 with their authors (MS-PPTX CT_CommentList,
// CT_AuthorList).
const (
	relCommentAuthors = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/commentAuthors"
	relModernComments = "http://schemas.microsoft.com/office/2018/10/relationships/comments"
	relModernAuthors  = "http://schemas.microsoft.com/office/2018/10/relationships/authors"
	nsP15             = "http://schemas.microsoft.com/office/powerpoint/2012/main"
	nsP188            = "http://schemas.microsoft.com/office/powerpoint/2018/8/main"
	nsAC              = "http://schemas.microsoft.com/office/drawing/2013/main/command"
)

// The box of a comment's marker on its slide, in points: its top-left
// corner is where the file places the comment, and a reader shows the
// annotation's icon there.
//
// # Corpus evidence
//
//   - probe, pptx: LibreOffice exports each comment of a slide with
//     exportNotes as a Text annotation 23.386 by 14.06 points, the box
//     Impress draws the marker of a comment by "JD" in; a longer author's
//     initials widen it. It places the box's corner at the comment's
//     p:pos read in eighths of a point and rounded to a grid of 44.986
//     points (p:pos 1440 at 179.94, 1000 at 134.96, 240 at 44.99, 160 at
//     0), a rounding PowerPoint does not make.
const (
	markerWidth  = 23.386
	markerHeight = 14.06
)

// eighthPoints is the unit of the p:pos of a comment: PowerPoint reads
// its x and y as ST_EighthPointMeasure where ECMA-376 types them
// ST_Coordinate ([MS-OI29500] 2.1.1137).
const eighthPoints = 8

// slideComments reads the comments of the slide in part, root its
// element, as its annotations write them: the comments part's p:cm (19.4.4
// cm) with its author (19.4.2 cmAuthor), date and text, a comment whose
// p15:parentCm names another a reply to it; and the modern comments'
// p188:cm with their p188:replyLst and status. Each is placed at its
// p:pos, a modern one's from the top-left corner of the shape it is
// anchored to. A comment without text and replies is left out.
func (r *reader) slideComments(part string, root *ooxml.Element) []slides.Comment {
	var out []slides.Comment
	// The slide's relationships have parsed already: its layout was found
	// through them.
	rels, _ := r.pkg.Relationships(r.ctx, part)
	for _, rel := range rels {
		if rel.External || !r.pkg.Has(rel.Target) {
			continue
		}
		switch rel.Type {
		case relComments:
			out = append(out, r.legacyComments(rel.Target)...)
		case relModernComments:
			out = append(out, r.modernComments(rel.Target, root)...)
		}
	}
	return out
}

// legacyComments reads the p:cmLst of the part name.
func (r *reader) legacyComments(name string) []slides.Comment {
	root, err := r.pkg.ParseXML(r.ctx, name, understood)
	if err != nil {
		r.warn(warn.PartMalformed, warn.Omitted, "a slide's comments do not parse; they are left out")
		return nil
	}
	authors := r.commentAuthors()
	type key struct{ author, idx string }
	byKey := map[key]int{}
	var out []slides.Comment
	var replies []struct {
		to key
		c  *typeset.Comment
	}
	for _, e := range root.Kids() {
		if !e.Is(nsP, "cm") {
			continue
		}
		c := r.comment(textOf(e.Child(nsP, "text")), authors[attr(e, "authorId")], attr(e, "dt"))
		if c == nil {
			continue
		}
		if pc := e.Find(nsP15, "parentCm"); pc != nil {
			if blank(c) {
				continue
			}
			replies = append(replies, struct {
				to key
				c  *typeset.Comment
			}{key{attr(pc, "authorId"), attr(pc, "idx")}, c})
			continue
		}
		pos := e.Child(nsP, "pos")
		x, _ := strconv.ParseFloat(attr(pos, "x"), 64)
		y, _ := strconv.ParseFloat(attr(pos, "y"), 64)
		byKey[key{attr(e, "authorId"), attr(e, "idx")}] = len(out)
		out = append(out, slides.Comment{At: markerBox(x/eighthPoints, y/eighthPoints), Comment: c})
	}
	for _, rp := range replies {
		i, ok := byKey[rp.to]
		if !ok {
			// A reply to no comment of the slide stands alone where its
			// thread would be.
			out = append(out, slides.Comment{At: markerBox(0, 0), Comment: rp.c})
			continue
		}
		p := out[i].Comment
		p.Replies = append(p.Replies, rp.c)
	}
	return slices.DeleteFunc(out, func(c slides.Comment) bool { return blank(c.Comment) && len(c.Comment.Replies) == 0 })
}

// blank reports whether the comment c has no text. One a reader answered is
// still written, to hold its replies.
func blank(c *typeset.Comment) bool { return strings.TrimSpace(c.Text) == "" }

// commentAuthors returns the presentation's comment authors (19.4.3
// cmAuthorLst), their names by id, read once.
func (r *reader) commentAuthors() map[string]string {
	if r.authors != nil {
		return r.authors
	}
	r.authors = map[string]string{}
	for _, rel := range []string{relCommentAuthors, relModernAuthors} {
		name := r.pkg.RelatedPart(r.ctx, r.main, rel)
		if name == "" {
			continue
		}
		root, err := r.pkg.ParseXML(r.ctx, name, understood)
		if err != nil {
			r.warn(warn.PartMalformed, warn.Omitted, "the comment authors do not parse; the comments name no author")
			continue
		}
		for _, e := range root.Kids() {
			if e.Is(nsP, "cmAuthor") || e.Is(nsP188, "author") {
				r.authors[attr(e, "id")] = attr(e, "name")
			}
		}
	}
	return r.authors
}

// modernComments reads the p188:cmLst of the part name, slide the root of
// the slide its comments are on.
func (r *reader) modernComments(name string, slide *ooxml.Element) []slides.Comment {
	root, err := r.pkg.ParseXML(r.ctx, name, understood)
	if err != nil {
		r.warn(warn.PartMalformed, warn.Omitted, "a slide's comments do not parse; they are left out")
		return nil
	}
	authors := r.commentAuthors()
	shapes := shapesByID(slide)
	var out []slides.Comment
	for _, e := range root.Kids() {
		if !e.Is(nsP188, "cm") {
			continue
		}
		c := r.comment(paragraphsText(e.Child(nsP188, "txBody")), authors[attr(e, "authorId")], attr(e, "created"))
		if c == nil {
			continue
		}
		status := attr(e, "status")
		c.Resolved = status == "resolved" || status == "closed"
		for _, rp := range e.Child(nsP188, "replyLst").Kids() {
			if !rp.Is(nsP188, "reply") {
				continue
			}
			if rc := r.comment(paragraphsText(rp.Child(nsP188, "txBody")), authors[attr(rp, "authorId")], attr(rp, "created")); rc != nil && !blank(rc) {
				c.Replies = append(c.Replies, rc)
			}
		}
		if blank(c) && len(c.Replies) == 0 {
			continue
		}
		ox, oy := anchorOrigin(e, shapes)
		pos := e.Child(nsP188, "pos")
		x, _ := strconv.ParseFloat(attr(pos, "x"), 64)
		y, _ := strconv.ParseFloat(attr(pos, "y"), 64)
		out = append(out, slides.Comment{At: markerBox(ox+x/emuPerPoint, oy+y/emuPerPoint), Comment: c})
	}
	return out
}

// anchorOrigin returns the top-left corner, in slide points, of the
// shape a modern comment e is anchored to (ac:deMkLst, its last
// ac:spMk's id naming one of shapes, the slide's by id), the slide's corner for a
// comment on the slide or on a shape the slide does not hold. A shape in
// a group is placed by its own offset.
func anchorOrigin(e *ooxml.Element, shapes map[string]*ooxml.Element) (float64, float64) {
	var id string
	for _, k := range e.Child(nsAC, "deMkLst").Kids() {
		if k.Is(nsAC, "spMk") || k.Is(nsAC, "picMk") || k.Is(nsAC, "graphicFrameMk") || k.Is(nsAC, "cxnSpMk") || k.Is(nsAC, "grpSpMk") {
			id = attr(k, "id")
		}
	}
	if id == "" {
		return 0, 0
	}
	hit := shapes[id]
	if hit == nil {
		return 0, 0
	}
	off := hit.Find(ooxml.NSA, "off")
	x, _ := strconv.ParseFloat(attr(off, "x"), 64)
	y, _ := strconv.ParseFloat(attr(off, "y"), 64)
	return x / emuPerPoint, y / emuPerPoint
}

// shapesByID returns the shapes of a slide's shape tree and its groups by the
// id of their p:cNvPr, the first in document order of each.
func shapesByID(slide *ooxml.Element) map[string]*ooxml.Element {
	out := map[string]*ooxml.Element{}
	var walk func(*ooxml.Element)
	walk = func(el *ooxml.Element) {
		for _, k := range el.Kids() {
			if id := shapeID(k); id != "" && out[id] == nil {
				out[id] = k
			}
			if k.Is(nsP, "grpSp") {
				walk(k)
			}
		}
	}
	walk(slide.Find(nsP, "spTree"))
	return out
}

// shapeID returns the id of the p:cNvPr of the shape el, in its
// non-visual properties (19.3.1.12 cNvPr), "" for none.
func shapeID(el *ooxml.Element) string {
	for _, k := range el.Kids() {
		if k.Space == nsP && strings.HasPrefix(k.Local, "nv") {
			return attr(k.Child(nsP, "cNvPr"), "id")
		}
	}
	return ""
}

// markerBox returns the box of a comment's marker whose corner is (x, y).
func markerBox(x, y float64) typeset.Rect {
	return typeset.Rect{X: x, Y: y, Width: markerWidth, Height: markerHeight}
}

// paragraphsText returns the text of a text body's paragraphs, one a line
// (21.1.2.2.6 p): each run's and field's text, a break as a line feed.
func paragraphsText(body *ooxml.Element) string {
	var paras []string
	for _, p := range body.Kids() {
		if !p.Is(ooxml.NSA, "p") {
			continue
		}
		var sb strings.Builder
		for _, k := range p.Kids() {
			switch {
			case k.Is(ooxml.NSA, "r"), k.Is(ooxml.NSA, "fld"):
				sb.WriteString(textOf(k.Child(ooxml.NSA, "t")))
			case k.Is(ooxml.NSA, "br"):
				sb.WriteByte('\n')
			}
		}
		paras = append(paras, sb.String())
	}
	return strings.Join(paras, "\n")
}

// comment returns the comment of text body by author, dated by the
// xsd:dateTime date, charged to the memory budget; nil when it refuses it.
func (r *reader) comment(body, author, date string) *typeset.Comment {
	if !r.model.Take(1, slides.CommentSize+int64(len(body)), "comments") {
		return nil
	}
	c := &typeset.Comment{Author: strings.ToValidUTF8(author, "\uFFFD"), Text: strings.ToValidUTF8(body, "\uFFFD")}
	c.Date, c.Zoned = office.CommentDate(date)
	return c
}

// textOf returns e's text, "" for a nil e.
func textOf(e *ooxml.Element) string {
	if e == nil {
		return ""
	}
	return e.Text
}
