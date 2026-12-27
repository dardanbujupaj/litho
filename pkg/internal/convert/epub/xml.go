package epub

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"

	"github.com/gotenberg/litho/pkg/internal/convert/html"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// The namespaces of the elements a content document draws.
const (
	nsXHTML  = "http://www.w3.org/1999/xhtml"
	nsSVG    = "http://www.w3.org/2000/svg"
	nsMathML = "http://www.w3.org/1998/Math/MathML"
	nsXLink  = "http://www.w3.org/1999/xlink"
	nsXML    = "http://www.w3.org/XML/1998/namespace"
	nsOPS    = "http://www.idpf.org/2007/ops"
)

// newDecoder returns a decoder of the XML document data that reads what
// books hold: an entity HTML defines, an ampersand or an attribute value
// left bare and, in a content document, a br, an img or a link never
// closed. It decodes the encoding a byte order mark or the XML declaration
// names, UTF-8 without one.
func newDecoder(ctx context.Context, data []byte, content bool) *xml.Decoder {
	marked := len(data) >= 2 && (data[0] == 0xfe && data[1] == 0xff || data[0] == 0xff && data[1] == 0xfe)
	if marked {
		// A byte order mark wins over the declaration, which the decoder
		// reads once the bytes are UTF-8. A marked text leaves nothing to
		// guess, which is all that warns or fails.
		if src, _, err := html.Decode(ctx, data); err == nil {
			data = []byte(src)
		}
	}
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimLeft(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), " \t\r\n")))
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
	return d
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
// [limits.ErrInputTooLarge] past [maxXMLElements] or [maxXMLDepth], and
// ctx's error when ctx ends first.
func parseXML(ctx context.Context, data []byte, content bool) (*dom.Node, error) {
	d := newDecoder(ctx, data, content)
	doc := &dom.Node{Type: dom.DocumentNode}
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
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%w: parsing XML: %w", office.ErrMalformed, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if count++; count > maxXMLElements {
				return nil, fmt.Errorf("%w: more than %d XML elements", limits.ErrInputTooLarge, maxXMLElements)
			}
			if count%1024 == 0 && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if depth++; depth > maxXMLDepth {
				return nil, fmt.Errorf("%w: XML nested past %d levels", limits.ErrInputTooLarge, maxXMLDepth)
			}
			flush()
			n := element(t, cur)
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

// element returns the node of the start tag t inside parent.
func element(t xml.StartElement, parent *dom.Node) *dom.Node {
	n := &dom.Node{Type: dom.ElementNode, Data: t.Name.Local, Namespace: namespaceOf(t.Name, parent)}
	if n.Namespace == "" {
		n.Data = strings.ToLower(n.Data)
		n.DataAtom = atom.Lookup([]byte(n.Data))
	}
	lang := ""
	for _, a := range t.Attr {
		if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
			continue
		}
		v := strings.ToValidUTF8(a.Value, "�")
		switch a.Name.Space {
		case nsXML, "xml":
			if a.Name.Local == "lang" {
				lang = v
			}
		case nsXLink, "xlink":
			n.Attr = append(n.Attr, dom.Attribute{Namespace: "xlink", Key: a.Name.Local, Val: v})
		case nsOPS, "epub":
			n.Attr = append(n.Attr, dom.Attribute{Namespace: css.OPSAttributeNamespace, Key: a.Name.Local, Val: v})
		case "":
			key := a.Name.Local
			if n.Namespace == "" {
				key = strings.ToLower(key)
			}
			if key == "lang" && lang != "" {
				continue
			}
			n.Attr = append(n.Attr, dom.Attribute{Key: key, Val: v})
		}
	}
	if lang != "" {
		// xml:lang is the language of an XML document's element, whatever
		// its lang attribute says (HTML Standard, 3.2.6.2).
		n.Attr = append(removeAttr(n.Attr, "lang"), dom.Attribute{Key: "lang", Val: lang})
	}
	return n
}

// removeAttr returns attrs without the attribute key.
func removeAttr(attrs []dom.Attribute, key string) []dom.Attribute {
	out := attrs[:0]
	for _, a := range attrs {
		if a.Namespace != "" || a.Key != key {
			out = append(out, a)
		}
	}
	return out
}

// namespaceOf returns the namespace an HTML parser gives the element name
// inside parent: "" for XHTML, "svg" and "math". A document that leaves the
// declarations out means what its names say. Any other namespace is kept.
func namespaceOf(name xml.Name, parent *dom.Node) string {
	inherited := parent.Namespace
	if inherited == "svg" && strings.EqualFold(parent.Data, "foreignObject") || inherited == "math" && parent.Data == "annotation-xml" {
		inherited = ""
	}
	switch name.Space {
	case nsSVG, "svg":
		return "svg"
	case nsMathML, "m", "mml", "math":
		return "math"
	case nsXHTML:
	case "":
		if inherited != "" {
			return inherited
		}
	default:
		return name.Space
	}
	switch name.Local {
	case "svg", "math":
		return name.Local
	}
	return ""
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
