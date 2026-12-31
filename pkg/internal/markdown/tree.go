package markdown

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/tagging"
)

// node is an element of the structure the writer reads: a structure element,
// with its standard role, or, with no role, a piece of content.
type node struct {
	role string
	kids []*node
	// content is the content of a node with no role.
	content *pageContent
	// alt is the element's /Alt text.
	alt string
	// numbering is the /ListNumbering attribute of a list (ISO 32000-1,
	// 14.8.5.5, Table 347), "" when it states none.
	numbering string
	// holds is what [holdsBlock] found, once asked.
	holds blockHold
}

// blockHold is what [holdsBlock] knows of a node.
type blockHold uint8

const (
	holdUnread blockHold = iota
	holdsNone
	holdsSome
)

// pageContent names content of a page: a marked-content sequence, or the
// operations that start within [start, end) of the page's content.
type pageContent struct {
	page int // the index of the page in the pages the writer reads
	// mcid is the identifier of the marked-content sequence, -1 when start
	// and end name the content.
	mcid       int
	start, end int
	// shows reports whether the content draws a glyph, once its page is read.
	shows bool
}

// roleArtifact marks page furniture [tagging.Classify] sets apart, a running
// header, footer or page number.
const roleArtifact = "Artifact"

// structTree builds the nodes of the document's structure tree, nil when it
// has none. pageIndex maps a page reference to its index in the pages the
// writer reads; content on any other page is left out. A tree nested past
// [document.MaxTreeDepth] is an error ([document.TreeTooDeep]).
func structTree(ctx context.Context, doc *document.Document, pageIndex map[ast.PdfIndirectRef]int) (*node, error) {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil || catalog == nil {
		return nil, nil //nolint:nilerr // An unresolvable catalog is null (ISO 32000-1, 7.3.10): no structure tree.
	}
	root, err := document.ResolveDict(ctx, doc, catalog.Dict["StructTreeRoot"])
	if err != nil || root == nil {
		return nil, nil //nolint:nilerr // An unresolvable /StructTreeRoot is null (ISO 32000-1, 7.3.10): no structure tree.
	}
	w := structWalker{
		doc:       doc,
		pageIndex: pageIndex,
		roleMap:   roleMap(ctx, doc, root["RoleMap"]),
		visited:   make(map[int]bool),
	}
	top := &node{role: "Document"}
	if err := document.Descend(ctx, ast.PdfArray{root["K"]}, position{parent: top, page: -1}, func(k ast.PdfObject, at position) (ast.PdfArray, position, error) {
		return w.kid(ctx, k, at)
	}); err != nil {
		return nil, err
	}
	return top, nil
}

// structWalker reads a structure tree into nodes.
type structWalker struct {
	doc       *document.Document
	pageIndex map[ast.PdfIndirectRef]int
	roleMap   map[string]string
	// visited holds the object numbers of the elements read: the structure
	// tree is a tree (ISO 32000-1, 14.7.2), so one reached twice is
	// malformed, and reading it again might not end.
	visited map[int]bool
}

// position is where the nodes of a list go: under parent, depth levels below the
// top, with page the index of the page the enclosing element's /Pg names, -1
// when none does.
type position struct {
	parent *node
	page   int
	depth  int
}

// kid appends to at.parent the node k names, an item of its /K, and
// returns what k holds with the position it goes to.
func (w *structWalker) kid(ctx context.Context, k ast.PdfObject, at position) (ast.PdfArray, position, error) {
	if document.VisitedBefore(k, w.visited) {
		return nil, at, nil
	}
	resolved, err := document.ResolveObject(ctx, w.doc, k)
	if err != nil {
		return nil, at, nil //nolint:nilerr // An unresolvable kid is null (ISO 32000-1, 7.3.10).
	}
	switch v := resolved.(type) {
	case ast.PdfArray:
		return v, at, nil
	case ast.PdfInt:
		w.content(at.parent, at.page, intconv.Clamp(int64(v)))
	case ast.PdfDict:
		if _, ok := v["S"]; ok {
			// The nodes are rendered by recursion.
			if at.depth == document.MaxTreeDepth {
				return nil, at, document.TreeTooDeep("the structure tree")
			}
			n := w.element(ctx, v)
			at.parent.kids = append(at.parent.kids, n)
			return ast.PdfArray{v["K"]}, position{parent: n, page: w.pageOf(v, at.page), depth: at.depth + 1}, nil
		}
		// A marked-content reference (ISO 32000-1, 14.7.4.3, Table 324).
		// One with /Stm marks content inside a form XObject or an
		// annotation's appearance, whose glyphs carry no MCID of the
		// page's own sequences, and an object reference marks no text.
		mcid, ok := v["MCID"].(ast.PdfInt)
		if !ok {
			return nil, at, nil
		}
		if _, inStream := v["Stm"]; inStream {
			return nil, at, nil
		}
		w.content(at.parent, w.pageOf(v, at.page), intconv.Clamp(int64(mcid)))
	}
	return nil, at, nil
}

// element reads the structure element dict, without its kids.
func (w *structWalker) element(ctx context.Context, dict ast.PdfDict) *node {
	n := &node{role: w.standardRole(dict["S"])}
	if alt, err := document.ResolveString(ctx, w.doc, dict["Alt"]); err == nil {
		n.alt = document.DecodePdfString(alt)
	}
	n.numbering = listNumbering(ctx, w.doc, dict["A"])
	return n
}

// content appends to parent the marked-content sequence mcid of page.
func (w *structWalker) content(parent *node, page, mcid int) {
	if page < 0 || mcid < 0 {
		return
	}
	parent.kids = append(parent.kids, &node{content: &pageContent{page: page, mcid: mcid}})
}

// pageOf returns the index of the page dict's /Pg names, or page when it
// names none the writer reads (ISO 32000-1, 14.7.2, Table 323: /Pg passes to
// the element's kids).
func (w *structWalker) pageOf(dict ast.PdfDict, page int) int {
	if ref, ok := dict["Pg"].(ast.PdfIndirectRef); ok {
		if i, ok := w.pageIndex[ref]; ok {
			return i
		}
		return -1
	}
	return page
}

// standardRole returns the standard structure type the /S value s maps to
// through the role map (ISO 32000-1, 14.8.4), s itself when it maps to none, as
// one of a cycle does. The map is rewritten to name the last role straight from
// each one followed, so a chain is followed once.
func (w *structWalker) standardRole(s ast.PdfObject) string {
	name, _ := s.(ast.PdfName)
	role := string(name)
	var chain []string
	seen := make(map[string]bool)
	for {
		mapped, ok := w.roleMap[role]
		if !ok || mapped == role {
			break
		}
		if seen[role] {
			role = string(name)
			break
		}
		seen[role] = true
		chain = append(chain, role)
		role = mapped
	}
	for _, from := range chain {
		w.roleMap[from] = role
	}
	return role
}

// roleMap reads a /RoleMap dictionary.
func roleMap(ctx context.Context, doc *document.Document, obj ast.PdfObject) map[string]string {
	d, err := document.ResolveDict(ctx, doc, obj)
	if err != nil || d == nil {
		return nil
	}
	out := make(map[string]string, len(d))
	for k, v := range d {
		if name, ok := v.(ast.PdfName); ok {
			out[string(k)] = string(name)
		}
	}
	return out
}

// listNumbering returns the /ListNumbering of the List attributes the /A
// value a holds: a dictionary, or an array of them, each possibly followed by
// a revision number (ISO 32000-1, 14.7.5.2).
func listNumbering(ctx context.Context, doc *document.Document, a ast.PdfObject) string {
	resolved, err := document.ResolveObject(ctx, doc, a)
	if err != nil {
		return ""
	}
	attrs := []ast.PdfObject{resolved}
	if arr, ok := resolved.(ast.PdfArray); ok {
		attrs = arr
	}
	for _, attr := range attrs {
		d, err := document.ResolveDict(ctx, doc, attr)
		if err != nil || d == nil {
			continue
		}
		if o, _ := d["O"].(ast.PdfName); o != "List" {
			continue
		}
		if numbering, ok := d["ListNumbering"].(ast.PdfName); ok {
			return string(numbering)
		}
	}
	return ""
}

// classifiedTree converts the elements [tagging.Layout] derives from the layout
// of the page at index i into nodes.
func classifiedTree(elements []*tagging.Element, i int) *node {
	var convert func(e *tagging.Element) *node
	convert = func(e *tagging.Element) *node {
		// The /Alt of a figure the layout finds is a placeholder naming the
		// image resource, not text describing it: it is left out.
		n := &node{role: string(e.Role)}
		if e.Pagination != "" {
			n.role = roleArtifact
		}
		if e.Span != nil {
			for _, span := range append([]tagging.ContentSpan{*e.Span}, e.Continued...) {
				n.kids = append(n.kids, &node{content: &pageContent{page: i, mcid: -1, start: span.Start, end: span.End}})
			}
		}
		for _, kid := range e.Kids {
			n.kids = append(n.kids, convert(kid))
		}
		return n
	}
	return convert(&tagging.Element{Role: tagging.RoleDocument, Kids: elements})
}
