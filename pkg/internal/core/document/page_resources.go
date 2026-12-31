package document

import (
	"context"
	"log/slog"
	"maps"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// resourceNode is the /Resources dictionary a node of the page tree states,
// over those its ancestors state. Pages that inherit the same dictionaries
// share the nodes that hold them.
type resourceNode struct {
	parent *resourceNode
	dict   ast.PdfDict
	ref    ast.PdfIndirectRef // of dict, zero for a direct one
}

// stackResources returns inherited with the /Resources of node on top:
// inherited itself when node states none that reads as a dictionary.
func stackResources(ctx context.Context, doc *Document, inherited *resourceNode, node ast.PdfDict) *resourceNode {
	entry, ok := node["Resources"]
	if !ok {
		return inherited
	}
	dict, err := ResolveDict(ctx, doc, entry)
	if err != nil {
		doc.Logger.Debug("resolving page tree /Resources", slog.Any("err", err))
		return inherited
	}
	if dict == nil {
		return inherited
	}
	ref, _ := entry.(ast.PdfIndirectRef)
	return &resourceNode{parent: inherited, dict: dict, ref: ref}
}

// mergedResources keeps the resources merged last, so that a caller asking for
// a page's several times while it works on the page merges them once.
type mergedResources struct {
	mu   sync.Mutex
	node *resourceNode
	dict ast.PdfDict
}

// SetResources gives a page built from a dictionary of its own the resources
// its names resolve in, for [Page.MergedResources] and DrawResources both.
func (p *Page) SetResources(dict ast.PdfDict) {
	p.DrawResources, p.resources = dict, nil
	if dict != nil {
		p.resources = &resourceNode{dict: dict}
	}
}

// MergedResources returns the page's /Resources merged with every ancestor's,
// nil when no node states any. The merge goes key by key: each category
// (/Font, /XObject, /ExtGState and the rest) lists what the page states, then
// what each ancestor adds under names no nearer node gives. A category that
// is no dictionary replaces the ancestors' whole.
//
// Deliberate leniency. ISO 32000-1, 7.7.3.4 makes /Resources inheritable,
// which means a node that states one replaces the ancestor's entirely, and
// that is what qpdf implements: it pushes an ancestor's /Resources onto a
// page only when the page states none. The merge instead keeps a page whose
// own dictionary is partial working, at the cost of listing a resource the
// page cannot legally name. A caller drawing the page reads DrawResources,
// which follows 7.7.3.4.
//
// The dictionary is shared: copy it before changing it. doc, the document of
// the page, keeps the one it merged last and no other. A page lists all its
// ancestors name, so the merges of a page tree take its pages times the
// entries of its root, and a caller keeps none past its work on the page.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_200_200147.pdf: the page tree root states /XObject
//     <</Im11 ...>> while most pages state a /Resources holding only /Font
//     and /ColorSpace, so the merge reports Im11 on every page and qpdf
//     reports it only on the first.
func (p *Page) MergedResources(ctx context.Context, doc *Document) ast.PdfDict {
	node := p.resources
	if node == nil {
		return nil
	}
	if node.parent == nil {
		return node.dict
	}

	last := &doc.merged
	last.mu.Lock()
	if last.node == node {
		defer last.mu.Unlock()
		return last.dict
	}
	last.mu.Unlock()

	dict, whole := node.merge(ctx, doc)
	if whole {
		last.mu.Lock()
		last.node, last.dict = node, dict
		last.mu.Unlock()
	}
	return dict
}

// resourceCategory is a category of a merge that several nodes state.
type resourceCategory struct {
	entries ast.PdfDict
	copied  bool // entries belongs to the merge, not to the document
	ends    bool // no ancestor further up adds to it
}

// merge returns the dictionaries of n and its ancestors merged as
// [Page.MergedResources] describes, and whether every one it needed read.
func (n *resourceNode) merge(ctx context.Context, doc *Document) (merged ast.PdfDict, whole bool) {
	whole = true
	resolve := func(key ast.PdfName, obj ast.PdfObject) ast.PdfDict {
		dict, err := ResolveDict(ctx, doc, obj)
		if err != nil {
			whole = false
			doc.Logger.Debug("resolving a category of the page's resources", slog.String("key", string(key)), slog.Any("err", err))
		}
		return dict
	}

	// read holds the dictionaries merged already, so that one every node
	// names costs one reading however deep the tree nests: the whole ones
	// under no key, and those of a category under its key.
	type reading struct {
		key ast.PdfName
		ref ast.PdfIndirectRef
	}
	read := make(map[reading]bool)
	again := func(key ast.PdfName, obj ast.PdfObject) bool {
		ref, ok := obj.(ast.PdfIndirectRef)
		if !ok || ref.ObjectNum == 0 {
			return false
		}
		if read[reading{key, ref}] {
			return true
		}
		read[reading{key, ref}] = true
		return false
	}

	merged = maps.Clone(n.dict)
	again("", n.ref)
	categories := make(map[ast.PdfName]*resourceCategory)
	for up := n.parent; up != nil; up = up.parent {
		if again("", up.ref) {
			continue
		}
		for key, inherited := range up.dict {
			nearer, stated := merged[key]
			if !stated {
				merged[key] = inherited
				continue
			}
			category := categories[key]
			if category == nil {
				again(key, nearer)
				category = &resourceCategory{entries: resolve(key, nearer)}
				category.ends = category.entries == nil
				categories[key] = category
			}
			if category.ends {
				continue
			}
			var entries ast.PdfDict // none more from one read already
			if !again(key, inherited) {
				if entries = resolve(key, inherited); entries == nil {
					category.ends = true
					continue
				}
			}
			if !category.copied {
				category.entries, category.copied = maps.Clone(category.entries), true
				merged[key] = category.entries
			}
			for name, entry := range entries {
				if _, given := category.entries[name]; !given {
					category.entries[name] = entry
				}
			}
		}
	}
	return merged, whole
}
