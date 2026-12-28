package epub

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// The media types the converter tells resources apart by (EPUB 3.3, 3.2 and
// OPS 2.0.1, 1.3.7).
const (
	mediaSVG = "image/svg+xml"
	mediaNCX = "application/x-dtbncx+xml"
)

// foreignTypes are the types of the documents a spine may list that the
// converter does not lay out, each with a fallback it may (EPUB 3.3, 3.5.1).
// A document of any other type is read as what it holds, since books state
// wrong ones.
var foreignTypes = map[string]bool{
	"application/pdf":           true,
	"application/x-dtbook+xml":  true,
	"application/x-dtbncx+xml":  true,
	"application/smil+xml":      true,
	"text/css":                  true,
	"application/oebps-package": true,
}

// manifestItem is one publication resource (EPUB 3.3, 5.6.2).
type manifestItem struct {
	id string
	// path is where the package holds it, "" for one it does not.
	path, mediaType string
	properties      []string
	// fallback is the id of the item to read in place of one of a type the
	// reading system does not (EPUB 3.3, 3.5.1).
	fallback string
	// overlay reports a content document with a media overlay.
	overlay bool
}

// isPicture reports a raster picture, which some books list in the spine.
func (it manifestItem) isPicture() bool {
	return strings.HasPrefix(it.mediaType, "image/") && it.mediaType != mediaSVG
}

// spineItem is one content document in reading order (EPUB 3.3, 5.7.2).
type spineItem struct {
	manifestItem
	linear bool
	// fixed reports a pre-paginated document (EPUB 3.3, 8.2.2.1).
	fixed bool
}

// book is what the converter reads of a book's package document.
type book struct {
	pkg *bookPackage
	// title, description, language and direction describe the book; authors
	// and subjects list its creators and subjects.
	title, description, language string
	authors, subjects            []string
	// spine lists the content documents in reading order.
	spine []spineItem
	// nav and ncx are the paths of the EPUB 3 navigation document and the
	// EPUB 2 table of contents, cover that of the cover picture and
	// coverPage that of the document the guide names as the cover, "" for
	// none.
	nav, ncx, cover, coverPage string
	// viewport is the size rendition:viewport gives the fixed documents
	// that state none, in CSS pixels.
	viewport viewport

	warnings warnings
}

// warnings gathers the warnings of a book, each once.
type warnings struct {
	list []typeset.Warning
	seen map[warningKey]bool
}

// warningKey tells two warnings apart, whatever their pages.
type warningKey struct {
	code warn.Code
	msg  string
}

// add records w unless one like it is recorded already, or [maxWarnings] are
// and it reports no limit reached.
func (l *warnings) add(w typeset.Warning) {
	k := warningKey{w.Code, w.Message}
	limit := w.Code == warn.LimitReached
	if l.seen[k] || len(l.list) > maxWarnings && !limit {
		return
	}
	if len(l.list) == maxWarnings && !limit {
		w = typeset.Warning{Code: warn.ContentUnsupported, Effect: warn.Approximated, Message: fmt.Sprintf("the book gives more than %d warnings; the others are not listed", maxWarnings)}
	}
	if l.seen == nil {
		l.seen = map[warningKey]bool{}
	}
	l.seen[k] = true
	l.list = append(l.list, w)
}

// note records a warning of no page.
func (l *warnings) note(code warn.Code, effect warn.Effect, format string, args ...any) {
	l.add(typeset.Warning{Code: code, Effect: effect, Message: fmt.Sprintf(format, args...)})
}

// guessed records list, the warnings of [parseContent] on the document name.
func (l *warnings) guessed(name string, list []typeset.Warning) {
	for _, w := range list {
		l.note(w.Code, w.Effect, "the document %s: %s", warn.Shown(name), w.Message)
	}
}

// openBook reads the container and the package document of the book pkg.
func openBook(ctx context.Context, pkg *bookPackage) (*book, error) {
	fonts, err := pkg.checkProtection(ctx)
	if err != nil {
		return nil, err
	}
	b := &book{pkg: pkg}
	at, err := b.packageDocument(ctx)
	if err != nil {
		return nil, err
	}
	data, release, err := pkg.document(at)
	if err != nil {
		return nil, fmt.Errorf("reading the package document: %w", err)
	}
	defer release()
	doc, err := parseXML(ctx, data, false)
	if err != nil {
		return nil, fmt.Errorf("parsing the package document %s: %w", warn.Shown(at), err)
	}
	root := rootOf(doc)
	fixed, unique, ids := b.readMetadata(root)
	pkg.unlock(fonts, unique, ids)
	items, err := b.readManifest(root, at)
	if err != nil {
		return nil, err
	}
	if err := b.readSpine(root, items, fixed); err != nil {
		return nil, err
	}
	b.readGuide(root, at)
	return b, nil
}

// packageDocument returns the path of the book's package document: that of
// the first rendition the container lists (EPUB 3.3, 4.2.6.3.1), else, in a
// package without a container that names one, the first .opf file.
func (b *book) packageDocument(ctx context.Context) (string, error) {
	data, release, err := b.pkg.document(containerPath)
	if err == nil {
		defer release()
		var doc *dom.Node
		if doc, err = parseXML(ctx, data, false); err == nil {
			for _, r := range descendants(doc, "rootfile") {
				if at := b.pkg.find(unescapePath(attr(r, "full-path"))); at != "" {
					return at, nil
				}
			}
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, office.ErrMalformed) {
		return "", err
	}
	var found []string
	for name := range b.pkg.files {
		if strings.EqualFold(path.Ext(name), ".opf") {
			found = append(found, name)
		}
	}
	if len(found) == 0 {
		return "", fmt.Errorf("%w: not an EPUB book: it has no package document", office.ErrMalformed)
	}
	at := slices.Min(found)
	b.warnings.note(warn.PartMalformed, warn.Approximated, "%s names no package document the book holds: %s was read", containerPath, warn.Shown(at))
	return at, nil
}

// readMetadata reads the metadata of the package document (EPUB 3.3, 5.5;
// OPF 2.0.1, 2.2) and returns whether its documents are pre-paginated unless
// the spine says otherwise, its unique identifier and all its identifiers.
func (b *book) readMetadata(root *dom.Node) (fixed bool, unique string, ids []string) {
	meta := child(root, "metadata")
	if meta == nil {
		return false, "", nil
	}
	// refines holds the title-type of each title by its id: a book of
	// several names the main one (EPUB 3.3, D.4.10).
	main := ""
	uniqueID := attr(root, "unique-identifier")
	for n := next(meta, meta, false); n != nil; n = next(n, meta, false) {
		if n.Type != dom.ElementNode {
			continue
		}
		switch strings.ToLower(n.Data) {
		case "meta":
			value := textOf(n)
			switch attr(n, "property") {
			case "title-type":
				if value == "main" && main == "" {
					main = strings.TrimPrefix(attr(n, "refines"), "#")
				}
			case "rendition:layout":
				fixed = attr(n, "refines") == "" && value == "pre-paginated"
			case "rendition:viewport":
				b.viewport = parseViewport(value)
			}
			switch strings.ToLower(attr(n, "name")) {
			case "cover":
				b.cover = attr(n, "content") // an item's id, resolved by readManifest
			case "fixed-layout":
				// Kindle's name for it, which EPUB 2 books carry.
				fixed = fixed || strings.EqualFold(attr(n, "content"), "true")
			}
		case "identifier":
			id := textOf(n)
			ids = append(ids, id)
			if uniqueID != "" && attr(n, "id") == uniqueID {
				unique = id
			}
		case "title":
			if b.title == "" {
				b.title = textOf(n)
			}
		case "creator":
			if v := textOf(n); v != "" && !slices.Contains(b.authors, v) {
				b.authors = append(b.authors, v)
			}
		case "subject":
			if v := textOf(n); v != "" && !slices.Contains(b.subjects, v) {
				b.subjects = append(b.subjects, v)
			}
		case "description":
			if b.description == "" {
				b.description = plainText(textOf(n))
			}
		case "language":
			if b.language == "" {
				b.language = languageTag(textOf(n))
			}
		}
	}
	if main != "" {
		for _, t := range descendants(meta, "title") {
			if v := textOf(t); attr(t, "id") == main && v != "" {
				b.title = v
			}
		}
	}
	if unique == "" && len(ids) > 0 {
		unique = ids[0]
	}
	return fixed, unique, ids
}

// languageTag returns tag as a PDF names a language (ISO 32000-1, 14.9.2.2),
// "" for one that is not well formed: books write "en_US", or "und" for a language
// they do not know.
func languageTag(tag string) string {
	tag = strings.ReplaceAll(tag, "_", "-")
	if strings.EqualFold(tag, "und") || len(tag) > 64 {
		return ""
	}
	allowed := "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for part := range strings.SplitSeq(tag, "-") {
		if part == "" || len(part) > 8 || strings.Trim(part, allowed) != "" {
			return ""
		}
		allowed += "0123456789" // in every part but the first
	}
	return tag
}

// plainText returns the text of s, a description that may be written as HTML
// (books escape it), on one line.
func plainText(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	var b strings.Builder
	for z := dom.NewTokenizer(strings.NewReader(s)); ; {
		switch z.Next() { //nolint:exhaustive // any other token parts two words
		case dom.ErrorToken:
			return strings.Join(strings.Fields(b.String()), " ")
		case dom.TextToken:
			b.Write(z.Text())
		default:
			b.WriteByte(' ')
		}
	}
}

// readManifest reads the manifest of the package document at (EPUB 3.3, 5.6)
// and returns its items by id.
func (b *book) readManifest(root *dom.Node, at string) (map[string]manifestItem, error) {
	coverID := b.cover
	b.cover = ""
	items := map[string]manifestItem{}
	man := child(root, "manifest")
	if man == nil {
		return items, nil
	}
	for _, n := range children(man, "item") {
		if err := b.pkg.mem.Charge(itemCost, "the manifest"); err != nil {
			return nil, err
		}
		it := manifestItem{
			id:         attr(n, "id"),
			mediaType:  strings.ToLower(strings.TrimSpace(attr(n, "media-type"))),
			properties: strings.Fields(attr(n, "properties")),
			fallback:   attr(n, "fallback"),
			overlay:    attr(n, "media-overlay") != "",
		}
		href, _, external := resolve(at, attr(n, "href"))
		if !external {
			it.path = b.pkg.find(href)
		}
		if _, dup := items[it.id]; !dup {
			items[it.id] = it
		}
		switch {
		case it.path == "":
		case slices.Contains(it.properties, "nav") && b.nav == "":
			b.nav = it.path
		case slices.Contains(it.properties, "cover-image"):
			b.cover = it.path
		case it.mediaType == mediaNCX && b.ncx == "":
			b.ncx = it.path
		}
	}
	if b.cover == "" {
		// EPUB 2 names the item by its id; some books give its path.
		if it, ok := items[coverID]; ok && strings.HasPrefix(it.mediaType, "image/") {
			b.cover = it.path
		} else if href, _, external := resolve(at, coverID); coverID != "" && !external && isPictureFile(href) {
			b.cover = b.pkg.find(href)
		}
	}
	return items, nil
}

// isPictureFile reports whether name is that of a picture a cover may be.
func isPictureFile(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".svg":
		return true
	}
	return false
}

// fallbacks finds the items to read in place of those of a type the reading
// system does not (EPUB 3.3, 3.5.1).
type fallbacks struct {
	items map[string]manifestItem
	// ends maps an item of such a type to the last of its chain, which may
	// loop.
	ends map[string]string
}

// of returns the item id, or the one its fallbacks lead to; false for none.
func (f *fallbacks) of(id string) (manifestItem, bool) {
	var chain []string
	for {
		it, ok := f.items[id]
		if !ok || !foreignTypes[it.mediaType] || it.fallback == "" {
			break
		}
		if end, seen := f.ends[id]; seen {
			id = end
			break
		}
		if f.ends == nil {
			f.ends = map[string]string{}
		}
		f.ends[id] = id
		chain = append(chain, id)
		id = it.fallback
	}
	for _, c := range chain {
		f.ends[c] = id
	}
	it, ok := f.items[id]
	return it, ok
}

// readSpine reads the spine (EPUB 3.3, 5.7): each document once, in reading
// order, those of the flow then those linear="no" sets aside, which only
// links reach. One that opens the book stays there: it is a cover.
func (b *book) readSpine(root *dom.Node, items map[string]manifestItem, fixed bool) error {
	spine := child(root, "spine")
	var refs []*dom.Node
	if spine != nil {
		refs = children(spine, "itemref")
		if it, ok := items[attr(spine, "toc")]; ok && it.path != "" {
			b.ncx = it.path
		}
	}
	seen := map[string]bool{}
	read := fallbacks{items: items}
	var aside []spineItem
	overlays, missing := 0, 0
	for _, r := range refs {
		it, ok := read.of(attr(r, "idref"))
		if !ok || it.path == "" {
			missing++
			if missing <= 8 {
				b.warnings.note(warn.PartMalformed, warn.Omitted, "the book lists a document it does not hold: %s", warn.Shown(attr(r, "idref")))
			}
			continue
		}
		if seen[it.path] {
			continue
		}
		seen[it.path] = true
		s := spineItem{manifestItem: it, linear: !strings.EqualFold(attr(r, "linear"), "no"), fixed: fixed}
		props := strings.Fields(attr(r, "properties"))
		switch {
		case slices.Contains(props, "rendition:layout-pre-paginated"):
			s.fixed = true
		case slices.Contains(props, "rendition:layout-reflowable"):
			s.fixed = false
		}
		if it.overlay {
			overlays++
		}
		if err := b.pkg.mem.Charge(itemCost, "the spine"); err != nil {
			return err
		}
		if s.linear || len(b.spine) == 0 {
			b.spine = append(b.spine, s)
		} else {
			aside = append(aside, s)
		}
	}
	b.spine = append(b.spine, aside...)
	if missing > 8 {
		b.warnings.note(warn.PartMalformed, warn.Omitted, "the book lists %d documents it does not hold", missing)
	}
	if overlays > 0 {
		b.warnings.note(warn.ContentUnsupported, warn.Omitted, "the narration of %d documents was left out: a PDF plays no media overlay", overlays)
	}
	if len(b.spine) == 0 {
		return fmt.Errorf("%w: the book has no document to read", office.ErrMalformed)
	}
	return nil
}

// readGuide reads the cover the guide of an EPUB 2 package document names
// (OPF 2.0.1, 2.6).
func (b *book) readGuide(root *dom.Node, at string) {
	guide := child(root, "guide")
	if guide == nil {
		return
	}
	for _, r := range children(guide, "reference") {
		if strings.EqualFold(strings.TrimSpace(attr(r, "type")), "cover") {
			if href, _, external := resolve(at, attr(r, "href")); !external {
				b.coverPage = b.pkg.find(href)
			}
			return
		}
	}
}

// metadata returns the document information of the PDF.
func (b *book) metadata() typeset.Metadata {
	return typeset.Metadata{
		Title:    b.title,
		Author:   strings.Join(b.authors, ", "),
		Subject:  b.description,
		Keywords: strings.Join(b.subjects, ", "),
		Lang:     b.language,
	}
}
