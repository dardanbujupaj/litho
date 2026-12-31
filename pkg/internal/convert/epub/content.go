package epub

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/internal/xmldom"
)

// linkScheme starts the URL of a link from one document of the book to
// another, "litho-book:12#note": the index of the document in the spine and
// the fragment. The HTML converter keeps it as it keeps any URL, and
// [converter.page] turns it into a destination in the PDF.
const linkScheme = "litho-book:"

// parseContent parses a content document or a navigation document: as XML,
// what EPUB asks for, else, for one that is not well-formed or whose root is
// no html or svg element, as an HTML parser reads it, in the encoding
// [html.Decode] finds, whose warnings it returns. It fails for a document
// past a cap and when ctx ends, never for its syntax.
func parseContent(ctx context.Context, data []byte) (*dom.Node, []typeset.Warning, error) {
	doc, err := parseXML(ctx, data, true)
	if err == nil {
		root := rootOf(doc)
		if root.DataAtom == atom.Html && root.Namespace == "" || root.Data == "svg" && root.Namespace == "svg" || child(root, "navMap") != nil {
			return doc, nil, nil
		}
	} else if !errors.Is(err, office.ErrMalformed) {
		return nil, nil, err
	}
	mem := limits.BudgetFrom(ctx)
	if err := mem.Charge(int64(len(data)), "the source"); err != nil {
		return nil, nil, err
	}
	defer mem.Release(int64(len(data)))
	src, guessed, err := html.Decode(ctx, data)
	if err != nil {
		return nil, nil, err
	}
	doc, err = html.ParseTree(ctx, src)
	if err != nil {
		return nil, nil, err
	}
	return doc, guessed, nil
}

// isBinary reports whether data, the content document of a book, is a file of
// another kind that no parser reads as text: a PDF file, or one that holds a
// zero byte in its first [binaryLook] and is not UTF-16.
func isBinary(data []byte) bool {
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		return true
	}
	if len(data) >= 2 && (data[0] == 0 || data[1] == 0 || data[0] == 0xFE && data[1] == 0xFF || data[0] == 0xFF && data[1] == 0xFE) {
		return false
	}
	return bytes.IndexByte(data[:min(binaryLook, len(data))], 0) >= 0
}

// binaryLook is how many bytes [isBinary] reads: the header of a picture, a sound
// or an archive holds a zero byte there. A text may hold one further on, or be
// padded with them.
const binaryLook = 64

// newElement returns an element of the HTML namespace.
func newElement(a atom.Atom, attrs ...dom.Attribute) *dom.Node {
	return &dom.Node{Type: dom.ElementNode, DataAtom: a, Data: a.String(), Attr: attrs}
}

// pageOf returns a document whose body holds content, its margins the page's
// own.
func pageOf(content *dom.Node, sheets []*dom.Node, css string) *dom.Node {
	doc := &dom.Node{Type: dom.DocumentNode}
	root, head, body := newElement(atom.Html), newElement(atom.Head), newElement(atom.Body)
	doc.AppendChild(root)
	root.AppendChild(head)
	root.AppendChild(body)
	style := newElement(atom.Style)
	style.AppendChild(&dom.Node{Type: dom.TextNode, Data: css})
	head.AppendChild(style)
	for _, s := range sheets {
		head.AppendChild(s)
	}
	body.AppendChild(content)
	return doc
}

// readContent parses data, the content document of the spine at index, into
// the tree the HTML converter lays out: an SVG document in a page of its
// own, the style sheets its processing instructions name linked, the
// content an epub:switch selects, the fences of its formulas written out, and
// each link to a document of the book under [linkScheme].
func (c *converter) readContent(ctx context.Context, data []byte, index int) (*dom.Node, error) {
	doc, guessed, err := parseContent(ctx, data)
	if err != nil {
		return nil, err
	}
	c.b.warnings.guessed(c.b.spine[index].path, guessed)
	sheets := styleLinks(doc)
	root := rootOf(doc)
	if root.Namespace == "svg" {
		doc.RemoveChild(root)
		doc = pageOf(root, sheets, "body { margin: 0 } svg { display: block }")
		root = rootOf(doc)
	} else if len(sheets) > 0 {
		head := child(root, "head")
		if head == nil {
			head = newElement(atom.Head)
			root.InsertBefore(head, root.FirstChild)
		}
		for _, s := range sheets {
			head.InsertBefore(s, head.FirstChild)
		}
	}
	for _, sw := range descendants(root, "switch") {
		if sw.Namespace == xmldom.NSOPS {
			selectCase(sw)
		}
	}
	expandFences(root)
	c.rewriteLinks(root, index)
	return doc, nil
}

// styleLinks returns a link element for each style sheet the processing
// instructions ahead of the root of doc name (Associating Style Sheets with
// XML documents 1.0, 3), but for an alternate one.
func styleLinks(doc *dom.Node) []*dom.Node {
	var out []*dom.Node
	for n := doc.FirstChild; n != nil; n = n.NextSibling {
		inst, ok := strings.CutPrefix(n.Data, "xml-stylesheet ")
		if n.Type != dom.CommentNode || !ok {
			continue
		}
		// The pseudo-attributes read as those of a tag.
		z := dom.NewTokenizer(strings.NewReader("<x " + strings.ReplaceAll(inst, ">", "&gt;") + ">"))
		if z.Next() != dom.StartTagToken {
			continue
		}
		at := map[string]string{}
		for _, a := range z.Token().Attr {
			at[a.Key] = a.Val
		}
		if at["href"] == "" || at["alternate"] == "yes" || at["type"] != "" && at["type"] != "text/css" {
			continue
		}
		link := newElement(atom.Link, dom.Attribute{Key: "rel", Val: "stylesheet"}, dom.Attribute{Key: "href", Val: at["href"]})
		if m := at["media"]; m != "" {
			link.Attr = append(link.Attr, dom.Attribute{Key: "media", Val: m})
		}
		out = append(out, link)
	}
	return out
}

// selectCase leaves in the epub:switch sw the first case litho draws, one of
// MathML or SVG, else the default (EPUB Content Documents 3.0.1, 2.3.3): the
// element is deprecated, and the books of its time hold formulas in it.
func selectCase(sw *dom.Node) {
	var keep *dom.Node
	for _, k := range children(sw, "case") {
		ns := strings.TrimSpace(attr(k, "required-namespace"))
		if ns == xmldom.NSMathML || ns == xmldom.NSSVG {
			keep = k
			break
		}
	}
	if keep == nil {
		keep = child(sw, "default")
	}
	for n := sw.FirstChild; n != nil; {
		following := n.NextSibling
		if n != keep {
			sw.RemoveChild(n)
		}
		n = following
	}
}

// rewriteLinks makes the links of the content document of the spine at index
// what the PDF links to: a link to another document of the book goes under
// [linkScheme], one to the document itself becomes its fragment, and one to
// a file the pages do not show loses its target, its text left as it is.
func (c *converter) rewriteLinks(root *dom.Node, index int) {
	self := c.b.spine[index].path
	for n := root; n != nil; n = next(n, root, false) {
		if n.Type != dom.ElementNode || n.Data != "a" && n.Data != "area" {
			continue
		}
		kept := n.Attr[:0]
		for _, a := range n.Attr {
			if a.Key == "href" && (a.Namespace == "" || a.Namespace == "xlink") {
				if a.Val = c.linkURL(self, a.Val); a.Val == "" {
					continue
				}
			}
			kept = append(kept, a)
		}
		n.Attr = kept
	}
}

// linkURL returns the URL a link of the document at self to href gets, ""
// for a link the PDF does not hold.
func (c *converter) linkURL(self, href string) string {
	at, frag, external := resolve(self, href)
	if external {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(href)), linkScheme) {
			return ""
		}
		return href
	}
	i, ok := c.at[c.b.pkg.find(at)]
	if !ok {
		c.b.warnings.note(warn.LinkUnresolved, warn.Omitted, "the link to %s was left out: no page shows that file", warn.Shown(at))
		return ""
	}
	fragment := "#" + url.PathEscape(frag)
	if c.b.spine[i].path == self {
		return fragment
	}
	return linkScheme + strconv.Itoa(i) + fragment
}

// parseLink reads a URL [converter.linkURL] made: the index of a document in
// the spine and a fragment.
func parseLink(u string) (index int, fragment string, ok bool) {
	rest, ok := strings.CutPrefix(u, linkScheme)
	if !ok {
		return 0, "", false
	}
	num, frag, _ := strings.Cut(rest, "#")
	index, err := intconv.Atoi(num)
	return index, unescapePath(frag), err == nil
}

// viewport is the size a fixed-layout document is made for, in CSS pixels;
// zero for none.
type viewport struct{ width, height float64 }

// maxViewport caps a side of a viewport: 19,200 CSS pixels, 14,400 points,
// the largest page side of ISO 32000-1, Annex C.2.
const maxViewport = 14400 / pointsPerPixel

// pointsPerPixel is the size of a CSS pixel (CSS Values 4, 6.2).
const pointsPerPixel = 0.75

// set reports a viewport both of whose sides are a page's.
func (v viewport) set() bool {
	return v.width >= 1 && v.height >= 1 && v.width <= maxViewport && v.height <= maxViewport
}

// parseViewport reads the width and height of a viewport meta element or of
// rendition:viewport (EPUB 3.3, 8.2.2.6).
func parseViewport(s string) viewport {
	var v viewport
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
		name, value, _ := strings.Cut(part, "=")
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "width":
			v.width = pixels(value)
		case "height":
			v.height = pixels(value)
		}
	}
	return v
}

// pixels reads a number of pixels, 0 for anything else.
func pixels(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), "px"), 64)
	if err != nil || !numeric.Finite(v) {
		return 0
	}
	return v
}

// viewportOf returns the size the document doc states: its viewport meta
// element, else, for a page of one drawing, the size or the viewBox of its
// svg element (EPUB 3.3, 8.2.2.6).
func viewportOf(doc *dom.Node) viewport {
	for _, m := range descendants(doc, "meta") {
		if strings.EqualFold(attr(m, "name"), "viewport") {
			if v := parseViewport(attr(m, "content")); v.set() {
				return v
			}
		}
	}
	svgs := descendants(doc, "svg")
	if len(svgs) == 0 {
		return viewport{}
	}
	v := viewport{pixels(attr(svgs[0], "width")), pixels(attr(svgs[0], "height"))}
	if v.set() {
		return v
	}
	box := strings.FieldsFunc(attr(svgs[0], "viewBox"), func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' })
	if len(box) == 4 {
		v = viewport{pixels(box[2]), pixels(box[3])}
	}
	return v
}

// onlyPicture returns the reference and the alternative text of the picture
// that is all the document doc shows, as a cover does; false when it shows
// anything else.
func onlyPicture(doc *dom.Node) (src, alt string, ok bool) {
	body := doc
	if bs := descendants(doc, "body"); len(bs) > 0 {
		body = bs[0]
	}
	for n := next(body, body, false); n != nil; n = next(n, body, false) {
		if n.Type == dom.TextNode && strings.TrimSpace(n.Data) != "" && !unshown(n.Parent) {
			return "", "", false
		}
		if n.Type != dom.ElementNode {
			continue
		}
		switch n.Data {
		case "img":
			if ok {
				return "", "", false
			}
			src, alt, ok = attr(n, "src"), attr(n, "alt"), true
		case "image":
			if ok {
				return "", "", false
			}
			ok = true
			for _, a := range n.Attr {
				if a.Key == "href" {
					src = a.Val
				}
			}
		case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "use", "hr", "video", "audio", "object", "iframe", "input", "canvas", "math":
			return "", "", false
		}
	}
	return src, alt, ok && src != ""
}

// unshown reports an element whose text the page does not show.
func unshown(n *dom.Node) bool {
	return slices.Contains([]string{"title", "desc", "style", "script", "metadata"}, n.Data)
}

// picturePage returns the document that shows the picture src over a whole
// page, as large as it fits.
func picturePage(src, alt string) *dom.Node {
	img := newElement(atom.Img, dom.Attribute{Key: "src", Val: src})
	if alt != "" {
		img.Attr = append(img.Attr, dom.Attribute{Key: "alt", Val: alt})
	}
	return pageOf(img, nil, "body { margin: 0 } img { display: block; width: 100vw; height: 100vh; object-fit: contain }")
}

// shows reports whether the document doc of the file at names the package
// file picture as one of its pictures.
func (b *book) shows(doc *dom.Node, at, picture string) bool {
	for n := next(doc, doc, false); n != nil; n = next(n, doc, false) {
		if n.Type != dom.ElementNode || n.Data != "img" && n.Data != "image" && n.Data != "object" {
			continue
		}
		for _, a := range n.Attr {
			if a.Key != "src" && a.Key != "href" && a.Key != "data" {
				continue
			}
			if p, _, external := resolve(at, a.Val); !external && b.pkg.find(p) == picture {
				return true
			}
		}
	}
	return false
}
