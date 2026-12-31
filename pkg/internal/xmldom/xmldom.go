package xmldom

import (
	"encoding/xml"
	"strings"

	dom "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/gotenberg/litho/pkg/internal/css"
)

// The XML namespaces of the elements and attributes [Element] reads.
const (
	NSSVG    = "http://www.w3.org/2000/svg"
	NSMathML = "http://www.w3.org/1998/Math/MathML"
	NSOPS    = "http://www.idpf.org/2007/ops"

	nsXHTML = "http://www.w3.org/1999/xhtml"
	nsXLink = "http://www.w3.org/1999/xlink"
	nsXML   = "http://www.w3.org/XML/1998/namespace"
)

// Element returns the node of the start tag t inside parent, its name and
// namespace those an HTML parser gives an XHTML, SVG or MathML element; any
// other element keeps its local name and its namespace. parent must not be
// nil, and the node is not appended to it.
//
// The node keeps the attributes in no namespace, their keys in lower case on
// an XHTML element, those of XLink under the namespace "xlink" and those of
// OPS under [css.OPSAttributeNamespace]. An xml:lang becomes lang and replaces the
// lang attribute, an empty one, which states no language, too. Namespace declarations and every other
// attribute are left out.
func Element(t xml.StartElement, parent *dom.Node) *dom.Node {
	n := &dom.Node{Type: dom.ElementNode, Data: t.Name.Local, Namespace: namespaceOf(t.Name, parent)}
	if n.Namespace == "" {
		n.Data = strings.ToLower(n.Data)
		n.DataAtom = atom.Lookup([]byte(n.Data))
	}
	lang, stated := "", false
	// The attributes gather on the stack, so that the node takes one slice of
	// their number. Few elements have more than the array holds.
	var buf [8]dom.Attribute
	attrs := buf[:0]
	for _, a := range t.Attr {
		if a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns" {
			continue
		}
		v := strings.ToValidUTF8(a.Value, "�")
		switch a.Name.Space {
		case nsXML, "xml":
			if a.Name.Local == "lang" {
				lang, stated = v, true
			}
		case nsXLink, "xlink":
			attrs = append(attrs, dom.Attribute{Namespace: "xlink", Key: a.Name.Local, Val: v})
		case NSOPS, "epub":
			attrs = append(attrs, dom.Attribute{Namespace: css.OPSAttributeNamespace, Key: a.Name.Local, Val: v})
		case "":
			key := a.Name.Local
			if n.Namespace == "" {
				key = strings.ToLower(key)
			}
			if key == "lang" && stated {
				continue
			}
			attrs = append(attrs, dom.Attribute{Key: key, Val: v})
		}
	}
	if stated {
		// xml:lang is the language of an XML document's element, whatever
		// its lang attribute says (HTML Standard, 3.2.6.2).
		attrs = append(removeAttr(attrs, "lang"), dom.Attribute{Key: "lang", Val: lang})
	}
	if len(attrs) > 0 {
		n.Attr = make([]dom.Attribute, len(attrs))
		copy(n.Attr, attrs)
	}
	return n
}

// removeAttr returns attrs without the attribute key of no namespace. It
// filters attrs in place.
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
	case NSSVG, "svg":
		return "svg"
	case NSMathML, "m", "mml", "math":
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
