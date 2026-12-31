package odf

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// The namespaces of ODF 1.3, Part 3, 1.5 (Table 1), and the LibreOffice
// extension namespaces its documents use.
const (
	NSOffice    = "urn:oasis:names:tc:opendocument:xmlns:office:1.0"
	NSStyle     = "urn:oasis:names:tc:opendocument:xmlns:style:1.0"
	NSText      = "urn:oasis:names:tc:opendocument:xmlns:text:1.0"
	NSTable     = "urn:oasis:names:tc:opendocument:xmlns:table:1.0"
	NSDraw      = "urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
	NSFO        = "urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0"
	NSSVG       = "urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0"
	NSXLink     = "http://www.w3.org/1999/xlink"
	NSDC        = "http://purl.org/dc/elements/1.1/"
	NSMeta      = "urn:oasis:names:tc:opendocument:xmlns:meta:1.0"
	NSNumber    = "urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0"
	NSForm      = "urn:oasis:names:tc:opendocument:xmlns:form:1.0"
	NSManifest  = "urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"
	NSXML       = "http://www.w3.org/XML/1998/namespace"
	NSLOExt     = "urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"
	NSOfficeOOO = "http://openoffice.org/2009/office"
)

// prefixes maps the namespaces property names are keyed by to their
// conventional prefixes (ODF 1.3, Part 3, 1.5): a document may bind any
// prefix, so [Props] keys use these.
var prefixes = map[string]string{
	NSOffice: "office", NSStyle: "style", NSText: "text", NSTable: "table",
	NSDraw: "draw", NSFO: "fo", NSSVG: "svg", NSXLink: "xlink", NSDC: "dc",
	NSMeta: "meta", NSNumber: "number", NSForm: "form", NSManifest: "manifest",
	NSXML: "xml", NSLOExt: "loext", NSOfficeOOO: "officeooo",
}

// qname returns the key of a name: its conventional prefix and local name,
// "fo:margin-left", or the namespace URI and the local name for a
// namespace without one.
func qname(n xml.Name) string {
	if p, ok := prefixes[n.Space]; ok {
		return p + ":" + n.Local
	}
	if n.Space == "" {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

// The bounds of the walks of one parsed XML document.
const (
	// MaxNodes is no bound of its own: the memory budget charges every
	// element and text node parsed, so a walk that counts its steps
	// against it visits a whole tree.
	MaxNodes = math.MaxInt
	// MaxDepth is the deepest level the walks of a parsed document follow:
	// [limits.MaxWalkDepth], which says why.
	MaxDepth = limits.MaxWalkDepth
)

// Element is one element of an XML document, or one of its text nodes:
// a text node has an empty Name and its characters in Text. Children are
// in document order. An Element is safe for concurrent reads. Once parsed,
// only [Package.DropContent] changes one.
type Element struct {
	Name     xml.Name
	Attr     []xml.Attr
	Children []*Element
	Text     string
}

// IsText reports a text node.
func (e *Element) IsText() bool { return e != nil && e.Name.Local == "" }

// Is reports an element of namespace space and local name local.
func (e *Element) Is(space, local string) bool {
	return e != nil && e.Name.Local == local && e.Name.Space == space
}

// A returns the value of the attribute space:local, "" when absent.
func (e *Element) A(space, local string) string {
	v, _ := e.Lookup(space, local)
	return v
}

// Lookup returns the value of the attribute space:local and whether it is
// present.
func (e *Element) Lookup(space, local string) (string, bool) {
	if e == nil {
		return "", false
	}
	for _, a := range e.Attr {
		if a.Name.Local == local && a.Name.Space == space {
			return a.Value, true
		}
	}
	return "", false
}

// Child returns the first child element space:local, nil when none.
func (e *Element) Child(space, local string) *Element {
	if e == nil {
		return nil
	}
	for _, c := range e.Children {
		if c.Is(space, local) {
			return c
		}
	}
	return nil
}

// All returns the child elements space:local in document order.
func (e *Element) All(space, local string) []*Element {
	if e == nil {
		return nil
	}
	var out []*Element
	for _, c := range e.Children {
		if c.Is(space, local) {
			out = append(out, c)
		}
	}
	return out
}

// TextContent returns the characters of e's text descendants in document
// order.
func (e *Element) TextContent() string {
	if e == nil {
		return ""
	}
	if e.IsText() {
		return e.Text
	}
	var b strings.Builder
	stack := []*Element{e}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.IsText() {
			b.WriteString(cur.Text)
			continue
		}
		for _, v := range slices.Backward(cur.Children) {
			stack = append(stack, v)
		}
	}
	return b.String()
}

// xmlChargeEvery is how many tokens the parser reads between two charges
// to the memory budget and two checks of its context.
const xmlChargeEvery = 4096

// nodeCost is what an element or a text node costs the memory budget: the
// [Element], 96 bytes on a 64-bit platform, its slot in its parent's
// children and the string of its name. An attribute adds attrSlotCost for
// each slot of the element's list, its xml.Attr, and attrCost for the
// strings of its name and value. A name longer than nameCover costs its
// bytes too, and so do the characters of a text node past textCover and of
// an attribute's value past valueCover ([office.TextCharge]).
//
// An end tag makes no node and costs nothing.
//
// # Corpus evidence
//
//   - probe, ods: 20,000 number cells as Calc writes them, of four attributes
//     and a paragraph, hold 649 bytes of live heap a cell against a charge of
//     768, and 20,000 text cells 437 against 480
//     (TestParseXML_ChargeCoversTheTree).
const (
	nodeCost     = 128
	attrSlotCost = 64
	attrCost     = 32
	nameCover    = 16
	textCover    = 16
	valueCover   = 8
)

// charge returns what the node e costs beside the characters it holds past
// its cover, and that cover.
func (e *Element) charge() (cost, cover int64) {
	if e.IsText() {
		return nodeCost, textCover
	}
	cost = nodeCost + int64(cap(e.Attr))*attrSlotCost + max(int64(len(e.Name.Local))-nameCover, 0)
	for i := range e.Attr {
		cost += attrCost + max(int64(len(e.Attr[i].Name.Local))-nameCover, 0)
	}
	return cost, int64(len(e.Attr)) * valueCover
}

// ParseXML parses the XML document data into its root element. A DOCTYPE
// is skipped, never processed, so no entity but the five predefined ones
// expands; a document that is not well-formed fails with
// office.ErrMalformed, one past [models.Limits.MaxConvertDepth] or the
// memory budget with limits.ErrInputTooLarge. It returns ctx's error when ctx
// ends first.
func ParseXML(ctx context.Context, data []byte) (*Element, error) {
	root, _, err := parseXML(ctx, office.NewTokenReader(bytes.NewReader(data), limits.BudgetFrom(ctx)))
	return root, err
}

// parseXML is [ParseXML] over in. It returns what the tree holds of the
// memory budget.
func parseXML(ctx context.Context, in *office.TokenReader) (*Element, *office.TreeHold, error) {
	d := xml.NewDecoder(in)
	d.Strict = true
	d.CharsetReader = charsetReader
	mem := limits.BudgetFrom(ctx)
	maxDepth := mem.Limits().MaxConvertDepth
	strs := office.NewTextCharge(mem)
	var (
		stack []*Element
		root  *Element
		count int
		// charged is what the nodes were charged, due what those made
		// since the last charge cost.
		charged, due int64
		// A text node's character data is its first token's string, and
		// once a second token comes, comments or processing instructions
		// between them, gathered in more until an element starts or ends,
		// so a text split into many tokens is copied once, not once a
		// token.
		more  []byte
		split *Element
	)
	gather := func() {
		if split != nil {
			split.Text = string(more)
			split, more = nil, more[:0]
		}
	}
	keep := func(e *Element) {
		cost, cover := e.charge()
		strs.Node(cost, cover)
		due += cost
	}
	settle := func() error {
		if err := mem.Charge(due, "XML trees"); err != nil {
			return err
		}
		charged, due = charged+due, 0
		return nil
	}
	for {
		tok, err := d.Token()
		// io.EOF alone ends the document: a failed read may wrap it.
		if err == io.EOF {
			break
		}
		if errors.Is(err, limits.ErrInputTooLarge) || errors.Is(err, office.ErrMalformed) {
			return nil, nil, err
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%w: parsing XML: %w", office.ErrMalformed, err)
		}
		in.Mark()
		count++
		if count%xmlChargeEvery == 0 {
			if err := settle(); err != nil {
				return nil, nil, err
			}
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		switch t := tok.(type) {
		case xml.StartElement:
			gather()
			if len(stack) >= maxDepth {
				// Refused rather than returned alone: a reader that goes on
				// without a part it cannot read would leave its content out.
				return nil, nil, mem.Refuse(limits.TooDeep(maxDepth))
			}
			el := &Element{Name: t.Name, Attr: t.Attr}
			keep(el)
			for _, a := range t.Attr {
				if err := strs.Add(len(a.Value)); err != nil {
					return nil, nil, err
				}
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, nil, fmt.Errorf("%w: parsing XML: a second root element", office.ErrMalformed)
				}
				root = el
			} else {
				p := stack[len(stack)-1]
				p.Children = append(p.Children, el)
			}
			stack = append(stack, el)
		case xml.EndElement:
			gather()
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) == 0 {
				continue
			}
			if err := strs.Add(len(t)); err != nil {
				return nil, nil, err
			}
			p := stack[len(stack)-1]
			if n := len(p.Children); n > 0 && p.Children[n-1].IsText() {
				if last := p.Children[n-1]; split != last {
					split, more = last, append(more[:0], last.Text...)
				}
				more = append(more, t...)
				continue
			}
			el := &Element{Text: string(t)}
			keep(el)
			p.Children = append(p.Children, el)
		}
	}
	if root == nil {
		return nil, nil, fmt.Errorf("%w: parsing XML: no root element", office.ErrMalformed)
	}
	// The nodes made since the last charge are the whole tree of a small
	// part.
	if err := settle(); err != nil {
		return nil, nil, err
	}
	if err := strs.Settle(); err != nil {
		return nil, nil, err
	}
	hold := strs.Hold(charged + strs.Charged())
	return root, &hold, nil
}
