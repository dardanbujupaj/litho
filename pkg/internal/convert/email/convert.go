package email

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	htmlconv "github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	rtfconv "github.com/gotenberg/litho/pkg/internal/convert/rtf"
	mail "github.com/gotenberg/litho/pkg/internal/email"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// blockGap is the room between the block and the body, in points.
const blockGap = 14

// maxBlockShare is the share of the page's height the block may take with a
// body below it on the page. A longer one, a message to hundreds, has pages
// of its own.
const maxBlockShare = 0.6

// Options is the setup of a conversion.
type Options struct {
	// Page is the setup of the pages, the network and the limits: what the
	// HTML converter takes of a caller. The document, its resources and its
	// base are set for each piece.
	Page htmlconv.Options
	// Locale is the locale the block's labels and dates print in, en-US for
	// "".
	Locale models.Locale
	// Keep tells whether the document carries the file n of [Files], from 0:
	// the block lists it either way. nil keeps every file.
	Keep func(n int) bool
	// Merged says that the caller puts the pages of the files after the
	// document's. It puts the outline's entries under one of its own, so the
	// message has none, and it reports the files that do not print.
	Merged bool
	// After is the number of pages the caller puts after the document's in
	// the same file, which the bands count.
	After int
}

// Convert lays m out, warnings those of its reader.
func Convert(ctx context.Context, m *mail.Message, warnings []typeset.Warning, fonts *text.Fonts, o Options) (*typeset.Document, error) {
	if o.Locale == "" {
		o.Locale = models.LocaleEnUS
	}
	if o.Page.MaxPages == 0 {
		o.Page.MaxPages = htmlconv.DefaultMaxPages
	}
	c := &converter{o: o, fonts: fonts, reads: htmlconv.NewReads()}
	mem := limits.BudgetFrom(ctx)
	before := mem.Passing()
	out, err := c.convert(ctx, m, warnings)
	if err != nil {
		return nil, err
	}
	if o.Page.CountsPages() && (c.pieces > 1 || o.After > 0) {
		// A band shows, or is chosen by, the page count: the message was laid
		// out once for it, and nothing of that layout is kept.
		c.total = len(c.doc.Pages) + o.After
		mem.Release(mem.Passing() - before)
		if out, err = c.convert(ctx, m, warnings); err != nil {
			return nil, err
		}
	}
	switch {
	case o.Page.OmitOutline:
	case o.Merged:
		c.doc.Outline = out.Kids
	default:
		c.doc.Outline = []typeset.Outline{out}
	}
	if c.doc.Metadata.Lang == "" {
		// No body names a language.
		c.doc.Metadata.Lang = m.Lang
	}
	if c.doc.Metadata.Lang == "" {
		c.doc.Metadata.Lang = o.Page.DefaultLang
	}
	for _, s := range c.spoken {
		for _, e := range s.elems {
			// A heading of a block is a subject, in its message's language.
			if e.Lang == "" && e.Role != "H1" && s.lang != "" && s.lang != c.doc.Metadata.Lang {
				e.Lang = s.lang
			}
		}
	}
	return c.doc, nil
}

// convert lays m out as the document of c, and returns its outline entry.
func (c *converter) convert(ctx context.Context, m *mail.Message, warnings []typeset.Warning) (typeset.Outline, error) {
	c.doc = &typeset.Document{
		Structure: &typeset.StructElem{Role: "Document"},
		Warnings:  slices.Clip(warnings),
		Metadata:  typeset.Metadata{Title: Title(m, c.o.Locale), Author: author(m)},
	}
	c.files, c.names, c.spoken, c.pieces, c.reported = 0, map[string]int{}, nil, 0, map[string]bool{}
	out, err := c.message(ctx, m, c.doc.Structure)
	if errors.Is(err, limits.ErrTooManyPages) {
		// The limit of the piece that passed it is what the pieces before it
		// left of the document's.
		err = limits.TooManyPages(c.o.Page.MaxPages)
	}
	return out, err
}

// Title returns the title of the document of m: its subject, or the words
// that stand for none in the language of loc.
func Title(m *mail.Message, loc models.Locale) string { return subject(m, loc) }

// Files returns the files of m and of the messages it forwards, in the order
// [Convert] meets them. The reader bounds how deep it calls itself.
func Files(m *mail.Message) []mail.Attachment {
	var out []mail.Attachment
	for _, a := range m.Attachments {
		if a.Message != nil {
			out = append(out, Files(a.Message)...)
			continue
		}
		out = append(out, a)
	}
	return out
}

// author returns who wrote m, "" for unknown.
func author(m *mail.Message) string {
	if len(m.From) == 0 {
		return ""
	}
	if a := m.From[0]; a.Name == "" {
		return a.Email
	}
	return m.From[0].Name
}

// converter lays the messages of one source out, in one document.
type converter struct {
	o     Options
	fonts *text.Fonts
	doc   *typeset.Document
	// reads counts what the messages read together.
	reads *htmlconv.Reads
	// total is the page count of the file, 0 while no one knows it.
	total int
	// pieces counts the documents whose pages follow one another.
	pieces int
	// reported holds the warnings without a page: a style sheet of the caller
	// gives one for each piece it styles.
	reported map[string]bool
	// files counts the files met.
	files int
	// names are the names of the document's files, which are unique.
	names map[string]int
	// spoken are the pieces laid out with their languages, for the elements
	// of another language than the document's to name theirs.
	spoken []spoken
}

// spoken is the structure of a piece of the document in one language.
type spoken struct {
	elems []*typeset.StructElem
	lang  string
}

// message lays m out at the end of the document, under parent, then the
// messages it forwards, and returns its outline entry. The reader bounds
// how deep it calls itself.
func (c *converter) message(ctx context.Context, m *mail.Message, parent *typeset.StructElem) (typeset.Outline, error) {
	first := len(c.doc.Pages) + 1
	entry := typeset.Outline{Title: subject(m, c.o.Locale), Dest: typeset.Dest{Page: first}}
	kids, err := c.lay(ctx, m, parent)
	if err != nil {
		return entry, err
	}
	entry.Kids = kids
	for _, a := range m.Attachments {
		if a.Message == nil {
			c.addFile(a)
			continue
		}
		sect := &typeset.StructElem{Role: "Sect", Title: subject(a.Message, c.o.Locale)}
		parent.Kids = append(parent.Kids, sect)
		kid, err := c.message(ctx, a.Message, sect)
		if err != nil {
			return entry, err
		}
		entry.Kids = append(entry.Kids, kid)
	}
	return entry, nil
}

// NotPrinted is the warning of a file name that carries pages the document does
// not show, kept when it is attached to it.
func NotPrinted(name string, kept bool, why string) typeset.Warning {
	attached := ""
	if kept {
		attached = ", and is attached to the PDF"
	}
	return typeset.Warning{Code: warn.ContentUnsupported, Effect: warn.Omitted, Message: fmt.Sprintf(
		"the attachment %q is not printed%s: %s", warn.Shown(name), attached, why)}
}

// addFile adds a to the document's files, described as the page lists it.
func (c *converter) addFile(a mail.Attachment) {
	n := c.files
	c.files++
	kept := c.o.Keep == nil || c.o.Keep(n)
	if a.Encrypted != "" && !c.o.Merged {
		c.doc.Warnings = append(c.doc.Warnings, NotPrinted(a.Name, kept, "it is encrypted with "+a.Encrypted))
	}
	if !kept {
		return
	}
	c.doc.Files = append(c.doc.Files, typeset.File{
		Name: mail.UniqueName(c.names, a.Name), Desc: a.Name + " (" + fileSize(a.Size, c.o.Locale) + ")",
		MIMEType: a.MIMEType, Size: a.Size, Open: a.Open,
	})
}

// lay lays the block and the body of m out on new pages.
func (c *converter) lay(ctx context.Context, m *mail.Message, parent *typeset.StructElem) ([]typeset.Outline, error) {
	block := block(m, c.o.Locale)
	head := func(o htmlconv.Options, in htmlconv.Inset) (*typeset.Document, htmlconv.Area, error) {
		o.Resources, o.OmitOutline = nil, true
		doc, area, err := c.html(ctx, block, o, in)
		if err != nil {
			err = fmt.Errorf("laying out the header of the message: %w", err)
		}
		return doc, area, err
	}
	// The bands and the page-margin boxes of a page the two share are drawn
	// once, with the body.
	bare := htmlconv.Inset{Bare: true}
	shared := c.o.Page
	shared.Bands = nil

	if len(m.Body) > 0 {
		// A single page takes the height of what it holds, unless a style
		// sheet states one.
		one := shared
		one.SinglePage, one.PreferCSSPageSize = true, false
		_, block, err := head(one, bare)
		if err != nil {
			return nil, err
		}
		top, page, err := head(shared, bare)
		if err != nil {
			return nil, err
		}
		if len(top.Pages) == 1 && (c.o.Page.SinglePage || block.Height <= maxBlockShare*page.Height) {
			body, area, err := c.body(ctx, m, block.Height+blockGap)
			if err == nil && area.Grown > 0 {
				// The block follows the content its header pushed down.
				bare.Top = area.Grown
				top, _, err = head(shared, bare)
			}
			switch {
			case err == nil:
				// Both have the same margins, so the block lies in the room the
				// body left. It comes first in the page's content, and so in its
				// text: the body is clipped below it.
				page := body.Pages[0]
				page.Content = append(top.Pages[0].Content, page.Content...)
				c.note(top, parent)
				return c.append(body, parent), nil
			case !errors.Is(err, typeset.ErrInvalidOptions):
				return nil, err
			}
			// A header or a footer leaves no room for both on a page.
		}
	}
	top, _, err := head(c.o.Page, htmlconv.Inset{})
	if err != nil {
		return nil, err
	}
	c.append(top, parent)
	if len(m.Body) == 0 {
		return nil, nil
	}
	body, _, err := c.body(ctx, m, 0)
	if err != nil {
		return nil, err
	}
	return c.append(body, parent), nil
}

// richText returns the rich text the body of m is, nil for another body.
func richText(m *mail.Message) []byte {
	if len(m.Body) != 1 {
		return nil
	}
	return m.Body[0].RTF
}

// body lays the body of m out, top points below the top of its first page.
func (c *converter) body(ctx context.Context, m *mail.Message, top float64) (*typeset.Document, htmlconv.Area, error) {
	setup := c.o.Page
	files := m.Files(ctx)
	setup.Resources = files
	var src string
	var warnings []typeset.Warning
	var charged int64
	var err error
	if rich := richText(m); rich != nil {
		src, setup.Resources, warnings, err = rtfconv.HTML(ctx, office.NewSource(rich))
	} else {
		src, charged, err = bodyHTML(ctx, m)
	}
	if err != nil {
		return nil, htmlconv.Area{}, err
	}
	if len(m.Body) == 1 {
		setup.BaseURL = baseURL(m.Body[0].Base)
	}
	if m.Lang != "" {
		setup.DefaultLang = m.Lang
	}
	symbols := office.NewSymbolCodes()
	doc, area, err := c.html(ctx, src, setup, htmlconv.Inset{Style: bodyStyle, Top: top, File: files.Path, Metafiles: true, Symbols: symbols})
	limits.BudgetFrom(ctx).Release(charged)
	if err != nil {
		return nil, area, fmt.Errorf("laying out the body of the message: %w", err)
	}
	if !symbols.Empty() {
		for _, p := range doc.Pages {
			symbols.Restore(p)
		}
	}
	doc.Warnings = slices.Concat(warnings, doc.Warnings)
	if doc.Metadata.Lang != "" && c.doc.Metadata.Lang == "" {
		c.doc.Metadata.Lang = doc.Metadata.Lang
	}
	return doc, area, nil
}

// html lays src out under the pages the document may still take, at its place
// after those it has.
func (c *converter) html(ctx context.Context, src string, o htmlconv.Options, in htmlconv.Inset) (*typeset.Document, htmlconv.Area, error) {
	before := len(c.doc.Pages)
	o.MaxPages -= before
	if o.MaxPages <= 0 {
		return nil, htmlconv.Area{}, limits.TooManyPages(c.o.Page.MaxPages)
	}
	o.PageCounterStart = min(o.PageCounterStart+before, htmlconv.MaxPageCounterStart)
	in.Place = htmlconv.Place{Title: c.doc.Metadata.Title, Before: before, Pages: c.total}
	in.Reads = c.reads
	return htmlconv.ConvertInset(ctx, strings.NewReader(src), c.fonts, o, in)
}

// append adds doc to the document, its pages after those there and its
// structure under parent, and returns its outline.
func (c *converter) append(doc *typeset.Document, parent *typeset.StructElem) []typeset.Outline {
	before := len(c.doc.Pages)
	for _, p := range doc.Pages {
		for i := range p.Links {
			if d := p.Links[i].Dest; d != nil {
				moved := *d
				moved.Page += before
				p.Links[i].Dest = &moved
			}
		}
	}
	c.note(doc, parent)
	c.pieces++
	c.doc.Pages = append(c.doc.Pages, doc.Pages...)
	return moved(doc.Outline, before)
}

// note adds what doc holds beside its pages, which go at the end of the
// document: its structure, under parent, and its warnings.
func (c *converter) note(doc *typeset.Document, parent *typeset.StructElem) {
	for _, w := range doc.Warnings {
		if w.Code == warn.CSSUnsupported && (strings.Contains(w.Message, `"mso-`) || strings.Contains(w.Message, "@list rule")) {
			// Word and Outlook write these for themselves: they change nothing
			// a browser shows.
			continue
		}
		if w.Page > 0 {
			w.Page += len(c.doc.Pages)
		} else {
			key := w.Code.String() + "\x00" + w.Message
			if c.reported[key] {
				continue
			}
			c.reported[key] = true
		}
		c.doc.Warnings = append(c.doc.Warnings, w)
	}
	if doc.Structure != nil {
		parent.Kids = append(parent.Kids, doc.Structure.Kids...)
		c.spoken = append(c.spoken, spoken{doc.Structure.Kids, doc.Metadata.Lang})
	}
}

// moved returns the outline list with each destination by pages later.
func moved(list []typeset.Outline, by int) []typeset.Outline {
	for i := range list {
		list[i].Dest.Page += by
		list[i].Kids = moved(list[i].Kids, by)
	}
	return list
}

// baseURL returns u when a document may have it as its own URL, else "".
func baseURL(u string) string {
	if p, err := url.Parse(u); err != nil || p.Scheme != "http" && p.Scheme != "https" || p.Host == "" {
		return ""
	}
	return u
}
