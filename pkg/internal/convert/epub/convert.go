package epub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"slices"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// Options configure [Convert]. The zero value lays the book out on A4 pages
// with the margins of the zero html.Options.
type Options struct {
	// HTML lays each content document out. Its Resources, BaseURL and
	// SinglePage do not apply: a book holds its own files and has pages.
	// DefaultLang is the language of a book that states none, and MaxPages
	// caps the pages of the whole book.
	HTML html.Options
	// MaxInputBytes caps the book's file and MaxParsedBytes the compressed
	// bytes of the parts the conversion parses (office.CheckParsedBytes),
	// zero for the defaults of package office.
	MaxInputBytes, MaxParsedBytes int64
	// SourceHold and TempDir say how the file is held ([office.SourceOptions]).
	SourceHold int64
	TempDir    string
	// Sink takes the pages as they are laid out, nil to return them in the
	// document.
	Sink typeset.PageSink
	// CountFirst asks for the page count before the first page goes to the
	// sink ([typeset.PageSink.Expect]), which otherwise comes when that costs
	// nothing.
	CountFirst bool
}

// converter lays out one book.
type converter struct {
	b      *book
	o      Options
	mem    *limits.Budget
	shared *html.Shared
	// callerSheets are the user style sheets of the caller, without
	// [readerSheet].
	callerSheets []string
	// at maps the path of a content document to its index in the spine.
	at map[string]int
	// parts holds what was laid out of each document of the spine.
	parts []part
	// late are the headers and the footers to draw as the file ends, nil for
	// none.
	late *html.Late
	// links are the links to resolve once every document has its pages.
	links []pendingLink
	pages int
	root  *typeset.StructElem
	// elems counts the elements of root; untagged is set once the sink
	// gave the tags up.
	elems    int64
	untagged bool
	outline  []typeset.Outline
	out      []*typeset.Page
}

// part is one content document laid out: its first page, 0 for one left out,
// and where its elements with an id landed.
type part struct {
	first   int
	anchors map[string]typeset.Dest
}

// pendingLink is a link of a page handed over, whose destination is written
// when the file ends.
type pendingLink struct {
	dest     *typeset.Dest
	index    int
	fragment string
}

// errEmpty reports a content document the book holds no readable bytes of.
var errEmpty = errors.New("the document does not read")

// Convert lays the EPUB book src out as one document (EPUB 2.0.1 and 3.3):
// each content document of the spine in turn, on pages of its own and under
// its own style sheets. See the package documentation for what is drawn.
//
// It fails with an error wrapping [office.ErrMalformed] for a source that is
// no book, [office.ErrEncrypted] for a copy-protected one,
// [limits.ErrInputTooLarge] and [limits.ErrTooManyPages] past a cap,
// [typeset.ErrInvalidOptions] for opts out of range, and ctx's error when
// ctx ends first. src is read to its end and never closed.
func Convert(ctx context.Context, src io.Reader, fonts *text.Fonts, opts Options) (*typeset.Document, error) {
	if fonts == nil {
		return nil, fmt.Errorf("%w: no font index", typeset.ErrInvalidOptions)
	}
	if opts.HTML.Resources != nil || opts.HTML.BaseURL != "" || opts.HTML.SinglePage {
		return nil, fmt.Errorf("%w: a book holds its own files and has pages: it takes no resources, no base URL and no single page", typeset.ErrInvalidOptions)
	}
	if opts.HTML.MaxPages == 0 {
		opts.HTML.MaxPages = html.DefaultMaxPages
	}
	source, err := office.ReadSource(ctx, src, office.SourceOptions{MaxBytes: opts.MaxInputBytes, Hold: opts.SourceHold, Dir: opts.TempDir})
	if err != nil {
		return nil, err
	}
	defer func() { _ = source.Close() }() // the book is read: a temp file that stays behind is the system's to remove
	pkg, err := openPackage(ctx, source, opts.MaxParsedBytes)
	if err != nil {
		return nil, err
	}
	b, err := openBook(ctx, pkg)
	if err != nil {
		return nil, err
	}
	opts.HTML.Resources = pkg
	if b.language != "" {
		opts.HTML.DefaultLang = b.language
	}
	callerSheets := opts.HTML.UserStylesheets
	opts.HTML.UserStylesheets = append([]string{readerSheet}, callerSheets...)
	c := &converter{b: b, o: opts, mem: limits.BudgetFrom(ctx), shared: html.NewShared(fonts), callerSheets: callerSheets}
	if err := c.addCover(ctx); err != nil {
		return nil, err
	}
	c.at = make(map[string]int, len(b.spine))
	for i, s := range b.spine {
		c.at[s.path] = i
	}
	delete(c.at, "")
	toc, err := b.tableOfContents(ctx, func(p string) bool { _, ok := c.at[p]; return ok })
	if err != nil {
		return nil, err
	}
	total := 0
	switch {
	case !opts.HTML.CountsPages():
	case !opts.CountFirst && opts.HTML.CanCountLate() && opts.HTML.LateFits(ctx, len(b.spine)):
		// A band shows, or is chosen by, the page count: the bands are drawn
		// once the book is laid out.
		c.late = &html.Late{}
	default:
		// The book is laid out once for its page count, and nothing of that
		// layout is kept.
		if err := c.layOut(ctx, 0, len(toc) > 0, false); err != nil {
			return nil, err
		}
		total = c.pages
		if opts.Sink != nil {
			opts.Sink.Expect(total)
		}
	}
	if err := c.layOut(ctx, total, len(toc) > 0, true); err != nil {
		return nil, err
	}
	c.resolveLinks()
	doc := &typeset.Document{Metadata: b.metadata(), Pages: c.out, Structure: c.root, Outline: c.outline}
	if doc.Metadata.Lang == "" {
		doc.Metadata.Lang = opts.HTML.DefaultLang
	}
	if !opts.HTML.OmitOutline && len(toc) > 0 {
		doc.Outline = c.bookmarks(toc)
	}
	doc.Warnings = b.warnings.list
	if c.late != nil {
		c.late.Resolve(c.pages, func(w typeset.Warning) {
			b.warnings.add(w)
			doc.Warnings = b.warnings.list
		})
	}
	return doc, nil
}

// readerSheet is what a reading system styles any book with, under the style
// sheets of the book: a picture is no larger than the page, which books made
// of scans count on. Without it a wide one would shrink the text beside it
// (html.Options.NoShrinkToFit), and a tall one leave a blank page behind. A
// formula takes a mathematical font where one is installed, whose brackets
// grow with what they hold: the math family alone names the one font Chromium
// asks for ([text.BrowserFamilies]).
const readerSheet = `img, svg { max-width: 100%; max-height: 95vh; object-fit: contain }
math { font-family: "Latin Modern Math", "STIX Two Math", "DejaVu Math TeX Gyre", math }`

// lonePictureSheet is added to it for a document that shows a picture alone:
// books ask for such a one to be as high as the page as max-height: 100%,
// which counts for nothing in a box of no set height (CSS Sizing 3, 5.1.1).
// The rest of the page is room for the margins around it.
const lonePictureSheet = "img, svg { max-width: 100% !important; max-height: 90vh !important }"

// coverLook is how many documents at the start of the spine may show the
// cover picture before the converter adds a page for it.
const coverLook = 3

// addCover adds a first page for the book's cover picture when the first
// documents do not show it: reading systems show it in their library, and
// many books hold it for that alone.
func (c *converter) addCover(ctx context.Context) error {
	b := c.b
	if b.cover == "" {
		return nil
	}
	for i, s := range b.spine[:min(coverLook, len(b.spine))] {
		if s.path == b.coverPage || s.path == b.cover {
			return nil
		}
		if s.isPicture() {
			continue
		}
		data, release, err := b.pkg.document(s.path)
		if err != nil {
			continue // layOut reads it again, and reports it
		}
		doc, _, err := parseContent(ctx, data)
		release()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		if b.shows(doc, s.path, b.cover) {
			return nil
		}
		if _, _, picture := onlyPicture(doc); picture && i == 0 {
			// The book opens on another rendering of its cover.
			return nil
		}
	}
	b.spine = slices.Insert(b.spine, 0, spineItem{linear: true})
	return nil
}

// layOut lays the documents of the spine out in order, in a book of total
// pages, 0 when not known. The pages go to the sink when keep is set; else
// they are counted and dropped. hasTOC leaves the headings of the documents
// out of the outline.
func (c *converter) layOut(ctx context.Context, total int, hasTOC, keep bool) error {
	c.pages, c.parts = 0, make([]part, len(c.b.spine))
	c.root = &typeset.StructElem{Role: "Document"}
	c.elems = 1
	for i := range c.b.spine {
		if err := ctx.Err(); err != nil {
			return err
		}
		before := c.mem.Passing()
		doc, anchors, err := c.document(ctx, i, total, hasTOC || !keep)
		if errors.Is(err, errEmpty) {
			continue
		}
		if errors.Is(err, limits.ErrTooManyPages) {
			return err // the book's, whatever document it reached the limit in
		}
		if err != nil {
			return fmt.Errorf("laying out %s: %w", warn.Shown(c.b.spine[i].path), err)
		}
		held := c.mem.Passing() - before
		c.parts[i].first = c.pages + 1
		if keep {
			if err := c.keep(ctx, i, doc, anchors); err != nil {
				return err
			}
		}
		c.pages += len(doc.Pages)
		// The pages are written, or dropped: what the layout charged for
		// the document is garbage, but for what the parts share.
		c.mem.Release(held)
	}
	if c.pages == 0 {
		return fmt.Errorf("%w: no document of the book reads", office.ErrMalformed)
	}
	return nil
}

// document reads and lays out the document of the spine at i.
func (c *converter) document(ctx context.Context, i, total int, omitOutline bool) (*typeset.Document, map[string]typeset.Dest, error) {
	s := c.b.spine[i]
	o := c.o.HTML
	if o.MaxPages -= c.pages; o.MaxPages <= 0 {
		return nil, nil, limits.TooManyPages(c.o.HTML.MaxPages)
	}
	o.OmitOutline = o.OmitOutline || omitOutline
	o.PageCounterStart = min(o.PageCounterStart+c.pages, html.MaxPageCounterStart)
	// Books set margins of a few pixels, or none, for a reading system that
	// adds its own around the page and shows no @page margin; printed, their
	// text would run to the edge of the sheet.
	p := html.Part{Path: s.path, Shared: c.shared, KeepMargins: true, Late: c.late, Place: html.Place{Title: c.b.title, Before: c.pages, Pages: total}}

	var doc *dom.Node
	size := 0
	picture := s.path == "" || s.isPicture()
	if picture {
		file := s.path
		if file == "" {
			file = c.b.cover
		}
		p.Path = file
		doc = picturePage((&url.URL{Path: "./" + path.Base(file)}).String(), c.coverText(i, ""))
	} else {
		// Its charge lasts as long as the layout, for the text of the tree.
		data, _, err := c.b.pkg.document(s.path)
		if err != nil {
			if limits.Stops(err) || ctx.Err() != nil {
				return nil, nil, err
			}
			c.b.warnings.note(warn.PartMalformed, warn.Omitted, "the document %s was left out: %v", warn.Shown(s.path), err)
			return nil, nil, errEmpty
		}
		if isBinary(data) {
			c.b.warnings.note(warn.ContentUnsupported, warn.Omitted, "the document %s was left out: it is no text but a file of the type %s, for which the book has no fallback", warn.Shown(s.path), warn.Shown(s.mediaType))
			return nil, nil, errEmpty
		}
		size = len(data)
		if doc, err = c.readContent(ctx, data, i); err != nil {
			return nil, nil, err
		}
		if src, alt, only := onlyPicture(doc); only && !s.fixed {
			if i == 0 {
				picture, doc = true, picturePage(src, c.coverText(i, alt))
			} else {
				o.UserStylesheets = append(slices.Clone(o.UserStylesheets), lonePictureSheet)
			}
		}
	}
	onePage, pageRule := picture, "margin: 0 !important"
	if s.fixed && !picture {
		v := viewportOf(doc)
		if !v.set() {
			v = c.b.viewport
		}
		if v.set() {
			onePage = true
			// As a page size of the document, which a paper of the caller
			// scales down to itself.
			pageRule += fmt.Sprintf("; size: %gpt %gpt !important", v.width*pointsPerPixel, v.height*pointsPerPixel)
		} else {
			c.b.warnings.note(warn.PageSetupUnsupported, warn.Approximated, "%s is made for a screen whose size it does not state: it was laid out on the pages of a text", warn.Shown(s.path))
		}
	}
	if onePage {
		o.MarginTop, o.MarginRight, o.MarginBottom, o.MarginLeft = 0, 0, 0, 0
		o.Bands, o.Scale, o.NoShrinkToFit = nil, 1, true
		o.UserStylesheets = append(slices.Clone(c.callerSheets), "@page { "+pageRule+" }")
	}
	out, anchors, err := html.ConvertPart(ctx, doc, size, o, p)
	if errors.Is(err, limits.ErrTooManyPages) {
		// Its limit is what the documents before it left of the book's.
		return nil, nil, limits.TooManyPages(c.o.HTML.MaxPages)
	}
	if err != nil {
		return nil, nil, err
	}
	if onePage {
		c.cutToOnePage(out, anchors, s.path)
	}
	return out, anchors, nil
}

// coverText returns the alternative text of the picture that is all the
// document of the spine at i shows: alt, the book's own, else the title of
// the book for the first one, its cover.
func (c *converter) coverText(i int, alt string) string {
	if alt == "" && i == 0 {
		return c.b.title
	}
	return alt
}

// cutToOnePage leaves the first page of out, a document made for one: a
// reading system shows nothing past its viewport.
func (c *converter) cutToOnePage(out *typeset.Document, anchors map[string]typeset.Dest, name string) {
	if len(out.Pages) <= 1 {
		return
	}
	for _, pg := range out.Pages[1:] {
		if len(pg.Content) > 0 {
			c.b.warnings.note(warn.ContentUnsupported, warn.Omitted, "%s holds more than its page shows: what passes the page was left out", warn.Shown(name))
			break
		}
	}
	out.Pages = out.Pages[:1]
	pg := out.Pages[0]
	pg.Links = slices.DeleteFunc(pg.Links, func(l typeset.Link) bool { return l.Dest != nil && l.Dest.Page > 1 })
	for id, d := range anchors {
		if d.Page > 1 {
			delete(anchors, id)
		}
	}
	out.Outline = slices.DeleteFunc(out.Outline, func(o typeset.Outline) bool { return o.Dest.Page > 1 })
	typeset.PruneStructure(out)
}

// keep hands the pages of doc, the document of the spine at i, to the sink,
// and joins its tags, its bookmarks and its warnings to the book's.
func (c *converter) keep(ctx context.Context, i int, doc *typeset.Document, anchors map[string]typeset.Dest) error {
	for _, w := range doc.Warnings {
		if w.Page > 0 {
			w.Page += c.pages
		}
		c.b.warnings.add(w)
	}
	if err := c.tag(ctx, doc); err != nil {
		return err
	}
	if err := c.mem.ChargeUnits(int64(len(anchors)), anchorCost, "link targets"); err != nil {
		return err
	}
	for id, d := range anchors {
		d.Page += c.pages
		anchors[id] = d
	}
	c.parts[i].anchors = anchors
	c.outline = append(c.outline, shifted(doc.Outline, c.pages)...)
	for _, pg := range doc.Pages {
		c.page(pg)
		if c.o.Sink == nil {
			c.out = append(c.out, pg)
			continue
		}
		if err := c.o.Sink.Page(ctx, pg); err != nil {
			return err
		}
	}
	return nil
}

// tag makes the structure tree of doc, which states its language, a Part of
// the book's.
func (c *converter) tag(ctx context.Context, doc *typeset.Document) error {
	st := doc.Structure
	if st == nil || c.untagged {
		c.root = nil
		return nil
	}
	n := typeset.CountElems(st)
	if err := c.mem.ChargeTags(n, structElemCost); err != nil {
		return err
	}
	c.elems += n
	if c.o.Sink != nil {
		tagged, err := c.o.Sink.Elements(ctx, c.elems)
		if err != nil {
			return err
		}
		if !tagged {
			c.untagged, c.root = true, nil
			return nil
		}
	}
	st.Role = "Part"
	c.root.Kids = append(c.root.Kids, st)
	return nil
}

// shifted moves the destinations of entries pages further.
func shifted(entries []typeset.Outline, pages int) []typeset.Outline {
	for i := range entries {
		entries[i].Dest.Page += pages
		entries[i].Kids = shifted(entries[i].Kids, pages)
	}
	return entries
}

// page readies the links of the page pg for the sink: a destination of the
// document counts its page in the book, and a link to another document gets
// a destination that [converter.resolveLinks] fills in, which the sink reads
// when the file ends.
func (c *converter) page(pg *typeset.Page) {
	for i := range pg.Links {
		l := &pg.Links[i]
		if l.Dest != nil {
			d := *l.Dest
			d.Page += c.pages
			l.Dest = &d
			continue
		}
		index, fragment, ok := parseLink(l.URI)
		if !ok {
			continue
		}
		l.URI, l.Dest = "", &typeset.Dest{Page: 1}
		c.links = append(c.links, pendingLink{dest: l.Dest, index: index, fragment: fragment})
	}
}

// dest returns where the fragment of the document of the spine at index
// landed: at the top of the document for none and for one the document does
// not hold, as a browser shows it. The page is 0 for a document left out.
func (c *converter) dest(index int, fragment string) typeset.Dest {
	p := c.parts[index]
	if d, ok := p.anchors[fragment]; ok && fragment != "" {
		return d
	}
	return typeset.Dest{Page: p.first}
}

// resolveLinks fills in the destinations of the links between documents.
func (c *converter) resolveLinks() {
	for _, l := range c.links {
		d := typeset.Dest{Page: 1}
		if l.index >= 0 && l.index < len(c.parts) {
			if at := c.dest(l.index, l.fragment); at.Page > 0 {
				d = at
			} else {
				c.b.warnings.note(warn.LinkUnresolved, warn.Approximated, "the links to %s go to the first page: that document was left out", warn.Shown(c.b.spine[l.index].path))
			}
		}
		if c.untagged {
			d.Elem = nil
		}
		*l.dest = d
	}
}

// bookmarks returns the outline of the table of contents entries: an entry
// that names no page of the book takes the place of the first one below it
// that does, and is left out without one.
func (c *converter) bookmarks(entries []tocEntry) []typeset.Outline {
	var out []typeset.Outline
	for _, e := range entries {
		o := typeset.Outline{Title: e.title, Kids: c.bookmarks(e.kids)}
		if i, ok := c.at[e.path]; ok && e.path != "" {
			o.Dest = c.dest(i, e.fragment)
		}
		if o.Dest.Page == 0 && len(o.Kids) > 0 {
			o.Dest = o.Kids[0].Dest
		}
		if o.Dest.Page == 0 || o.Title == "" {
			// Without a title or a place, the entries below stand for it.
			out = append(out, o.Kids...)
			continue
		}
		if c.untagged {
			o.Dest.Elem = nil
		}
		out = append(out, o)
	}
	return out
}
