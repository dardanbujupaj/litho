package epub

import (
	"context"
	"slices"
	"strings"

	dom "golang.org/x/net/html"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// tocEntry is one entry of the table of contents: its label, the document
// and the fragment it names, "" for none, and the entries below it.
type tocEntry struct {
	title, path, fragment string
	kids                  []tocEntry
}

// tableOfContents reads the book's table of contents: the toc of its
// navigation document (EPUB 3.3, 7.4.2), else its NCX (OPF 2.0.1, 2.4.1),
// nil when neither names a document of the spine. inSpine reports one that
// does.
func (b *book) tableOfContents(ctx context.Context, inSpine func(path string) bool) ([]tocEntry, error) {
	for _, src := range []struct {
		path string
		read func(*tocReader, *dom.Node) []tocEntry
	}{{b.nav, (*tocReader).nav}, {b.ncx, (*tocReader).ncx}} {
		if src.path == "" {
			continue
		}
		data, release, err := b.pkg.document(src.path)
		var doc *dom.Node
		if err == nil {
			var guessed []typeset.Warning
			doc, guessed, err = parseContent(ctx, data)
			release()
			b.warnings.guessed(src.path, guessed)
		}
		if err != nil {
			if limits.Stops(err) {
				return nil, err
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			b.warnings.note(warn.PartMalformed, warn.Omitted, "the table of contents %s was left out: %v", warn.Shown(src.path), err)
			continue
		}
		r := &tocReader{at: src.path, pkg: b.pkg}
		entries := src.read(r, doc)
		if err := ctx.Err(); err != nil {
			return nil, err // the budget refused an entry
		}
		if namesSpine(entries, inSpine) {
			return entries, nil
		}
	}
	return nil, nil
}

// namesSpine reports whether an entry of entries, at any level, names a
// document of the spine.
func namesSpine(entries []tocEntry, inSpine func(string) bool) bool {
	return slices.ContainsFunc(entries, func(e tocEntry) bool {
		return e.path != "" && inSpine(e.path) || namesSpine(e.kids, inSpine)
	})
}

// tocReader reads the entries of the table of contents at a path of pkg.
type tocReader struct {
	at  string
	pkg *bookPackage
}

// entry returns the entry of the label title and the reference href.
func (r *tocReader) entry(title, href string) tocEntry {
	e := tocEntry{title: title}
	r.pkg.mem.Take(1, itemCost+int64(len(title)+len(href)), "the table of contents")
	if at, frag, external := resolve(r.at, href); href != "" && !external {
		e.path, e.fragment = r.pkg.find(at), frag
	}
	return e
}

// nav returns the entries of the toc nav of a navigation document: that of
// epub:type toc, else, in a document that marks none, the first nav that
// holds a list.
func (r *tocReader) nav(doc *dom.Node) []tocEntry {
	var toc *dom.Node
	for _, n := range descendants(doc, "nav") {
		kind := epubType(n)
		if slices.Contains(kind, "toc") {
			toc = n
			break
		}
		if toc == nil && len(kind) == 0 {
			toc = n
		}
	}
	if toc == nil {
		return nil
	}
	if ol := child(toc, "ol"); ol != nil {
		return r.list(ol, 1)
	}
	return nil
}

// list returns the entries of the ol element ol of a nav, at depth.
func (r *tocReader) list(ol *dom.Node, depth int) []tocEntry {
	var out []tocEntry
	for _, li := range children(ol, "li") {
		var e tocEntry
		if as := firstOutside(li, "a", "ol"); as != nil {
			e = r.entry(textOf(as), attr(as, "href"))
		} else if span := child(li, "span"); span != nil {
			e.title = textOf(span)
		}
		if sub := child(li, "ol"); sub != nil {
			kids := r.list(sub, min(depth+1, maxTOCDepth+1))
			if depth >= maxTOCDepth {
				// Past the cap the entries below stand beside this one.
				out = append(append(out, e), kids...)
				continue
			}
			e.kids = kids
		}
		out = append(out, e)
	}
	return out
}

// firstOutside returns the first element called name below n that no element
// called stop holds, nil for none.
func firstOutside(n *dom.Node, name, stop string) *dom.Node {
	var skip bool
	for c := next(n, n, false); c != nil; c = next(c, n, skip) {
		skip = c.Type == dom.ElementNode && strings.EqualFold(c.Data, stop)
		if c.Type == dom.ElementNode && strings.EqualFold(c.Data, name) {
			return c
		}
	}
	return nil
}

// ncx returns the entries of the navMap of an NCX (ANSI/NISO Z39.86-2005,
// 8.4.3).
func (r *tocReader) ncx(doc *dom.Node) []tocEntry {
	maps := descendants(doc, "navMap")
	if len(maps) == 0 {
		return nil
	}
	return r.points(maps[0], 1)
}

// points returns the entries of the navPoint children of n, at depth.
func (r *tocReader) points(n *dom.Node, depth int) []tocEntry {
	var out []tocEntry
	for _, p := range children(n, "navPoint") {
		title, src := "", ""
		if l := child(p, "navLabel"); l != nil {
			title = textOf(l)
		}
		if c := child(p, "content"); c != nil {
			src = attr(c, "src")
		}
		e := r.entry(title, src)
		kids := r.points(p, min(depth+1, maxTOCDepth+1))
		if depth >= maxTOCDepth {
			out = append(append(out, e), kids...)
			continue
		}
		e.kids = kids
		out = append(out, e)
	}
	return out
}
