package epub

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/xmldom"
)

// newDecoder returns a decoder of the XML document data that reads what
// books hold: an entity HTML defines, an ampersand or an attribute value
// left bare and, in a content document, a br, an img or a link never
// closed. It decodes the encoding a byte order mark or the XML declaration
// names, UTF-8 without one. The caller marks the returned reader at each token.
func newDecoder(ctx context.Context, data []byte, content bool) (*xml.Decoder, *office.TokenReader) {
	marked := len(data) >= 2 && (data[0] == 0xfe && data[1] == 0xff || data[0] == 0xff && data[1] == 0xfe)
	if marked {
		// A byte order mark wins over the declaration, which the decoder
		// reads once the bytes are UTF-8. A marked text leaves nothing to
		// guess, which is all that warns or fails.
		if src, _, err := html.Decode(ctx, data); err == nil {
			data = []byte(src)
		}
	}
	data = bytes.TrimLeft(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), " \t\r\n")
	in := office.NewTokenReader(untilEnd{ctx, bytes.NewReader(data)}, limits.BudgetFrom(ctx))
	d := xml.NewDecoder(in)
	d.Strict = false
	if content {
		// A package document's meta and link hold text.
		d.AutoClose = xml.HTMLAutoClose
	}
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(label string, in io.Reader) (io.Reader, error) {
		if marked {
			return in, nil
		}
		return charset.NewReaderLabel(label, in)
	}
	return d, in
}

// untilEnd reads r until ctx ends: a decoder reads a comment of any length
// before it returns a token.
type untilEnd struct {
	ctx context.Context //nolint:containedctx // lives for one parse
	r   io.Reader
}

func (u untilEnd) Read(p []byte) (int, error) {
	if err := u.ctx.Err(); err != nil {
		return 0, err
	}
	return u.r.Read(p)
}

// parseXML parses the XML document data, a content document of the book when
// content is set and a file of the package otherwise, into the tree the HTML
// converter lays out, and returns its document node. An XHTML, SVG or MathML
// element has the name and namespace an HTML parser gives it, so that the
// converter reads it; any other element keeps its local name and its
// namespace. A DOCTYPE is skipped, never processed: no entity but XML's and
// HTML's expands.
//
// It fails with [office.ErrMalformed] for data that is not XML,
// [limits.ErrInputTooLarge] past [maxXMLDepth] or the memory budget, which it
// charges for the tree while it makes it, and ctx's error when ctx ends first.
func parseXML(ctx context.Context, data []byte, content bool) (*dom.Node, error) {
	d, in := newDecoder(ctx, data, content)
	doc := &dom.Node{Type: dom.DocumentNode}
	mem, held := limits.BudgetFrom(ctx), int64(0)
	defer func() { mem.Release(held) }()
	maxDepth := min(mem.Limits().MaxConvertDepth, maxXMLDepth)
	cur, depth, count := doc, 0, 0
	// run gathers the character data up to the next tag: comments and
	// CDATA sections split it into any number of tokens.
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			cur.AppendChild(&dom.Node{Type: dom.TextNode, Data: strings.ToValidUTF8(run.String(), "�")})
			run.Reset()
		}
	}
	for {
		tok, err := d.Token()
		if err == io.EOF { // a failed read may wrap it
			break
		}
		if err != nil {
			if refused := mem.Err(); refused != nil {
				return nil, refused
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			return nil, fmt.Errorf("%w: parsing XML: %w", office.ErrMalformed, err)
		}
		in.Mark()
		switch t := tok.(type) {
		case xml.StartElement:
			cost := limits.XMLElementCost + int64(len(t.Attr))*attrCost
			if err := mem.Charge(cost, "XML elements"); err != nil {
				return nil, err
			}
			held += cost
			if count++; count%1024 == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if depth++; depth > maxDepth {
				if maxDepth < maxXMLDepth {
					return nil, limits.TooDeep(maxDepth)
				}
				return nil, fmt.Errorf("%w: past %d", html.ErrTooDeep, maxXMLDepth)
			}
			flush()
			n := xmldom.Element(t, cur)
			cur.AppendChild(n)
			cur = n
		case xml.EndElement:
			// The decoder closes what an end tag closes: every end it
			// returns is that of cur.
			flush()
			if cur != doc {
				cur, depth = cur.Parent, depth-1
			}
		case xml.CharData:
			if cur != doc {
				// The run, and the string the node keeps of it.
				cost := 2 * int64(len(t))
				if err := mem.Charge(cost, "the text of a document"); err != nil {
					return nil, err
				}
				held += cost
				run.Write(t)
			}
		case xml.ProcInst:
			// The style sheets of a document (Associating Style Sheets with
			// XML documents 1.0) are read by [styleLinks].
			if cur == doc && t.Target == "xml-stylesheet" {
				doc.AppendChild(&dom.Node{Type: dom.CommentNode, Data: "xml-stylesheet " + string(t.Inst)})
			}
		case xml.Comment, xml.Directive:
		}
	}
	if rootOf(doc) == nil {
		return nil, fmt.Errorf("%w: an XML document without a root element", office.ErrMalformed)
	}
	return doc, nil
}

// rootOf returns the root element of the document doc, nil for none.
func rootOf(doc *dom.Node) *dom.Node {
	for c := doc.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == dom.ElementNode {
			return c
		}
	}
	return nil
}

// child returns the first child element of n of that local name, nil for
// none.
func child(n *dom.Node, name string) *dom.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == dom.ElementNode && strings.EqualFold(c.Data, name) {
			return c
		}
	}
	return nil
}

// children returns the child elements of n of that local name.
func children(n *dom.Node, name string) []*dom.Node {
	var out []*dom.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == dom.ElementNode && strings.EqualFold(c.Data, name) {
			out = append(out, c)
		}
	}
	return out
}

// next returns the node after n in document order below root, nil at the
// end, going past n's descendants when skip is set.
func next(n, root *dom.Node, skip bool) *dom.Node {
	if !skip && n.FirstChild != nil {
		return n.FirstChild
	}
	for n != nil && n != root {
		if n.NextSibling != nil {
			return n.NextSibling
		}
		n = n.Parent
	}
	return nil
}

// descendants returns the elements below n of that local name, in document
// order.
func descendants(n *dom.Node, name string) []*dom.Node {
	var out []*dom.Node
	for c := next(n, n, false); c != nil; c = next(c, n, false) {
		if c.Type == dom.ElementNode && strings.EqualFold(c.Data, name) {
			out = append(out, c)
		}
	}
	return out
}

// attr returns the value of n's attribute key, in no namespace, "" for none.
func attr(n *dom.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

// epubType returns the values of n's epub:type attribute (EPUB 3.3, 6.1.2),
// under the name an HTML parser gives it too.
func epubType(n *dom.Node) []string {
	for _, a := range n.Attr {
		if a.Namespace == css.OPSAttributeNamespace && a.Key == "type" || a.Namespace == "" && a.Key == "epub:type" {
			return strings.Fields(a.Val)
		}
	}
	return nil
}

// textOf returns the text below n, its white space collapsed.
func textOf(n *dom.Node) string {
	var b strings.Builder
	for c := next(n, n, false); c != nil; c = next(c, n, false) {
		if c.Type == dom.TextNode {
			b.WriteString(c.Data)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
