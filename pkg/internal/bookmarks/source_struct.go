package bookmarks

import (
	"context"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/models"
)

// headingTypes are the structure element types recognized as headings.
// Keys include standard ISO 32000 types and common remappings.
var headingTypes = map[string]int{
	"Title": 1,
	"H":     1, // generic heading (PDF 2.0)
	"H1":    1,
	"H2":    2,
	"H3":    3,
	"H4":    4,
	"H5":    5,
	"H6":    6,
}

// GenerateFromStructTree walks the document's structure tree and extracts
// headings as a hierarchical bookmark list. Returns nil if the document has
// no structure tree, or if no headings are found.
//
// pageRefToNum maps a page indirect reference to its 1-based page number.
// mcidTextByPage maps (pageNum, MCID) to the text on that page.
func GenerateFromStructTree(
	ctx context.Context,
	doc *document.Document,
	pageRefToNum map[ast.PdfIndirectRef]int,
	mcidTextByPage map[int]map[int]string,
	opts Options,
) ([]models.Bookmark, error) {
	opts.applyDefaults()

	// Recovered ref first (ISO 32000-1 §7.5.5 Table 15: /Root shall be the
	// catalog), falling back to the raw trailer ref when no catalog object is
	// found at all, so a file this used to read is never read less well.
	catalogRef, ok := doc.CatalogRef(ctx)
	if !ok {
		catalogRef, ok = doc.Index.Trailer["Root"].(ast.PdfIndirectRef)
	}
	if !ok {
		return nil, nil
	}
	catalog, err := document.ResolveDict(ctx, doc, catalogRef)
	if err != nil || catalog == nil {
		return nil, nil //nolint:nilerr // An unresolvable catalog is null (ISO 32000-1, 7.3.10): no structure tree to draw bookmarks from.
	}
	strTreeObj, ok := catalog["StructTreeRoot"]
	if !ok {
		return nil, nil
	}
	strTree, err := document.ResolveDict(ctx, doc, strTreeObj)
	if err != nil || strTree == nil {
		return nil, nil //nolint:nilerr // An unresolvable /StructTreeRoot is null (ISO 32000-1, 7.3.10): no structure tree to draw bookmarks from.
	}

	// Resolve RoleMap if present: non-standard type → standard type.
	roleMap := resolveRoleMap(ctx, doc, strTree["RoleMap"])

	candidates := headingCandidates(ctx, doc, strTree, roleMap, pageRefToNum, mcidTextByPage, opts)
	if len(candidates) == 0 {
		return nil, nil
	}

	// Build a level map from the candidates' "fontSize" field (repurposed
	// as the heading level × -1 so larger = earlier).
	levels := make(map[float64]int)
	for _, c := range candidates {
		lvl := max(int(-c.fontSize), 1)
		levels[c.fontSize] = lvl
	}

	return buildBookmarkTree(candidates, levels), nil
}

// structNode is a value of a /K entry a walk has yet to read, and the page its
// marked content is on unless it names another.
type structNode struct {
	obj  ast.PdfObject
	page int
}

// structNodes holds the nodes a walk of a structure tree has yet to read, the
// next one last. The walk keeps its own stack: the file sets the depth of the
// tree, and a goroutine stack that runs out ends the process, which no recover
// catches.
type structNodes struct {
	nodes []structNode
	// visited marks each node by object number: the structure tree is a tree,
	// so a /K entry reached twice is malformed, and an element that names
	// itself would never end. A direct dictionary carries no object number and
	// cannot name itself, so it needs no mark.
	visited map[int]bool
}

// next returns the next value of the tree in its order, resolved, and false
// when none is left. An array is read as the values it holds.
func (n *structNodes) next(ctx context.Context, doc *document.Document) (structNode, bool) {
	for len(n.nodes) > 0 && ctx.Err() == nil {
		node := n.nodes[len(n.nodes)-1]
		n.nodes = n.nodes[:len(n.nodes)-1]
		if document.VisitedBefore(node.obj, n.visited) {
			continue
		}
		resolved, err := document.ResolveObject(ctx, doc, node.obj)
		if err != nil {
			continue
		}
		kids, isArray := resolved.(ast.PdfArray)
		if !isArray {
			return structNode{obj: resolved, page: node.page}, true
		}
		for _, kid := range slices.Backward(kids) {
			n.nodes = append(n.nodes, structNode{obj: kid, page: node.page})
		}
	}
	return structNode{}, false
}

// add puts the kids of an element before the nodes left.
func (n *structNodes) add(kids ast.PdfObject, page int) {
	n.nodes = append(n.nodes, structNode{obj: kids, page: page})
}

// pageOf returns the page the /Pg of a structure tree dictionary names, and
// inherited when it names none.
func pageOf(dict ast.PdfDict, inherited int, pageRefToNum map[ast.PdfIndirectRef]int) int {
	if ref, ok := dict["Pg"].(ast.PdfIndirectRef); ok {
		if num, ok := pageRefToNum[ref]; ok {
			return num
		}
	}
	return inherited
}

// headingCandidates returns the headings of the structure tree root in its
// order, with their inferred page numbers.
func headingCandidates(
	ctx context.Context,
	doc *document.Document,
	root ast.PdfDict,
	roleMap map[string]string,
	pageRefToNum map[ast.PdfIndirectRef]int,
	mcidTextByPage map[int]map[int]string,
	opts Options,
) []headingCandidate {
	var out []headingCandidate
	left := structNodes{visited: make(map[int]bool)}
	left.add(root["K"], pageOf(root, 0, pageRefToNum))
	for node, ok := left.next(ctx, doc); ok; node, ok = left.next(ctx, doc) {
		// MCR and OBJR dictionaries have no /S and are not elements.
		elem, isDict := node.obj.(ast.PdfDict)
		if _, hasS := elem["S"]; !isDict || !hasS {
			continue
		}
		page := pageOf(elem, node.page, pageRefToNum)

		// The structure type, a non-standard one remapped via RoleMap.
		sType := ""
		if name, ok := elem["S"].(ast.PdfName); ok {
			sType = string(name)
		}
		if mapped := roleMap[sType]; mapped != "" {
			sType = mapped
		}
		if level, isHeading := headingTypes[sType]; isHeading && level <= opts.MaxDepth {
			text := collectStructText(ctx, doc, elem["K"], page, pageRefToNum, mcidTextByPage)
			text = normalizeTitle(text, opts.MaxTitleLength)
			if text != "" && page > 0 {
				out = append(out, headingCandidate{
					text:     text,
					fontSize: float64(-level), // repurpose to carry level
					pageNum:  page,
				})
			}
		}
		if kids, ok := elem["K"]; ok {
			left.add(kids, page)
		}
	}
	return out
}

// collectStructText walks the subtree of the /K entry kids and concatenates
// all text from referenced MCIDs.
func collectStructText(
	ctx context.Context,
	doc *document.Document,
	kids ast.PdfObject,
	currentPage int,
	pageRefToNum map[ast.PdfIndirectRef]int,
	mcidTextByPage map[int]map[int]string,
) string {
	var sb strings.Builder
	add := func(page int, mcid ast.PdfInt) {
		if text, ok := mcidTextByPage[page][intconv.Clamp(mcid)]; ok {
			if sb.Len() > 0 {
				sb.WriteByte(' ')
			}
			sb.WriteString(text)
		}
	}
	// A fresh visited set per heading. Sharing the walk's would make a kid that
	// two elements legitimately reference readable for the first heading only,
	// which is why widgetFieldRoot keeps two sets rather than one.
	left := structNodes{visited: make(map[int]bool)}
	left.add(kids, currentPage)
	for node, ok := left.next(ctx, doc); ok; node, ok = left.next(ctx, doc) {
		switch v := node.obj.(type) {
		case ast.PdfInt:
			// Direct MCID on the current page.
			add(node.page, v)
		case ast.PdfDict:
			// MCR, OBJR, or nested struct elem.
			page := pageOf(v, node.page, pageRefToNum)
			if mcid, ok := v["MCID"].(ast.PdfInt); ok {
				add(page, mcid)
			}
			if nested, ok := v["K"]; ok {
				left.add(nested, page)
			}
		}
	}
	return sb.String()
}

// resolveRoleMap extracts the /RoleMap dictionary from a StructTreeRoot.
// Returns a map of non-standard type → standard type.
func resolveRoleMap(ctx context.Context, doc *document.Document, obj ast.PdfObject) map[string]string {
	if obj == nil {
		return nil
	}
	d, err := document.ResolveDict(ctx, doc, obj)
	if err != nil || d == nil {
		return nil
	}
	result := make(map[string]string, len(d))
	for k, v := range d {
		if name, ok := v.(ast.PdfName); ok {
			result[string(k)] = string(name)
		}
	}
	return result
}
