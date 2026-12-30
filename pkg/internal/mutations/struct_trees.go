package mutations

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// treeLeafEntries caps the key and value pairs one leaf of a number or name
// tree litho writes holds. ISO 32000-1, 7.9.6 and 7.9.7 set no bound, but ISO
// 19005-1, 6.1.12 (Table 1) caps an array at 8191 elements, so a /Nums or
// /Names array holding more than 4095 pairs would make a PDF/A-1 output fail
// for the tree litho built. Not an anti-DoS guard: it shapes the output.
const treeLeafEntries = 2048

// buildNumberTree writes entries as a number tree (ISO 32000-1, 7.9.7) and
// returns its root. A tree of at most [treeLeafEntries] keys is one node
// holding /Nums; a larger one is split into leaves under intermediate nodes,
// each with the /Limits Table 37 requires of it.
func buildNumberTree(alloc *writer.ObjAllocator, entries map[int]ast.PdfObject) ast.PdfIndirectRef {
	keys := slices.Sorted(maps.Keys(entries))
	pairs := make([]treePair, len(keys))
	for i, key := range keys {
		pairs[i] = treePair{key: ast.PdfInt(key), value: entries[key]}
	}
	return buildTree(alloc, pairs, "Nums")
}

// buildNameTree writes entries as a name tree (ISO 32000-1, 7.9.6), keyed by
// the byte strings of its map, in the lexical order the clause requires.
func buildNameTree(alloc *writer.ObjAllocator, entries map[string]ast.PdfObject) ast.PdfIndirectRef {
	keys := slices.SortedFunc(maps.Keys(entries), func(a, b string) int { return bytes.Compare([]byte(a), []byte(b)) })
	pairs := make([]treePair, len(keys))
	for i, key := range keys {
		pairs[i] = treePair{key: ast.PdfString(key), value: entries[key]}
	}
	return buildTree(alloc, pairs, "Names")
}

// treePair is one key and value of a number or name tree.
type treePair struct {
	key   ast.PdfObject
	value ast.PdfObject
}

// buildTree writes pairs, sorted, as a tree whose leaves hold them under
// leafKey, and returns its root. The root carries no /Limits (ISO 32000-1,
// Table 36 and Table 37).
func buildTree(alloc *writer.ObjAllocator, pairs []treePair, leafKey ast.PdfName) ast.PdfIndirectRef {
	if len(pairs) <= treeLeafEntries {
		leaf := make(ast.PdfArray, 0, 2*len(pairs))
		for _, pair := range pairs {
			leaf = append(leaf, pair.key, pair.value)
		}
		return alloc.Alloc(ast.PdfDict{leafKey: leaf})
	}
	type node struct {
		ref         ast.PdfIndirectRef
		first, last ast.PdfObject
	}
	var level []node
	for start := 0; start < len(pairs); start += treeLeafEntries {
		chunk := pairs[start:min(start+treeLeafEntries, len(pairs))]
		leaf := make(ast.PdfArray, 0, 2*len(chunk))
		for _, pair := range chunk {
			leaf = append(leaf, pair.key, pair.value)
		}
		first, last := chunk[0].key, chunk[len(chunk)-1].key
		ref := alloc.Alloc(ast.PdfDict{leafKey: leaf, "Limits": ast.PdfArray{first, last}})
		level = append(level, node{ref: ref, first: first, last: last})
	}
	for len(level) > treeLeafEntries {
		var up []node
		for start := 0; start < len(level); start += treeLeafEntries {
			chunk := level[start:min(start+treeLeafEntries, len(level))]
			kids := make(ast.PdfArray, len(chunk))
			for i, n := range chunk {
				kids[i] = n.ref
			}
			first, last := chunk[0].first, chunk[len(chunk)-1].last
			ref := alloc.Alloc(ast.PdfDict{"Kids": kids, "Limits": ast.PdfArray{first, last}})
			up = append(up, node{ref: ref, first: first, last: last})
		}
		level = up
	}
	kids := make(ast.PdfArray, len(level))
	for i, n := range level {
		kids[i] = n.ref
	}
	return alloc.Alloc(ast.PdfDict{"Kids": kids})
}

// readNameTree returns every key and value of the name tree rooted at obj
// (ISO 32000-1, 7.9.6), read from alloc first, keyed by the raw bytes of each
// key. ok is false when the tree cannot be read whole: a node that does not
// resolve, or a /Names array of odd length or with a key that is not a string.
// An absent tree reads as an empty one. The first value listed for a key is
// the one kept, as a lookup finds it.
func readNameTree(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, obj ast.PdfObject) (map[string]ast.PdfObject, bool) {
	entries := make(map[string]ast.PdfObject)
	ok := readTree(ctx, alloc, doc, obj, "Names", func(key, value ast.PdfObject) bool {
		resolved, err := resolveAllocFirst(ctx, alloc, doc, key)
		if err != nil {
			return false
		}
		s, isString := resolved.(ast.PdfString)
		if !isString {
			return false
		}
		if _, seen := entries[string(s)]; !seen {
			entries[string(s)] = value
		}
		return true
	})
	if !ok {
		return nil, false
	}
	return entries, true
}

// errTreeUnread ends [readTree] at a node it cannot read.
var errTreeUnread = errors.New("a tree node does not read")

// readTree calls pair with each key and value of the name or number tree
// rooted at root, whose leaves hold them under leafKey, read from alloc first,
// in the order the tree lists them. It reports whether the tree was read
// whole, false when a node does not resolve, a leaf array has an odd length,
// pair returns false or ctx ended. An absent tree has no pair. Each node and
// each /Kids array is read once ([document.VisitedBefore]): a repeat adds
// nothing the first read did not.
func readTree(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, root ast.PdfObject, leafKey ast.PdfName, pair func(key, value ast.PdfObject) bool) bool {
	if root == nil {
		return true
	}
	visited := make(map[int]bool)
	err := document.Descend(ctx, ast.PdfArray{root}, struct{}{}, func(node ast.PdfObject, down struct{}) (ast.PdfArray, struct{}, error) {
		if document.VisitedBefore(node, visited) {
			return nil, down, nil
		}
		dict, err := resolveDictAllocFirst(ctx, alloc, doc, node)
		if err != nil || dict == nil {
			return nil, down, errTreeUnread
		}
		if leafObj, has := dict[leafKey]; has {
			leaf, err := resolveArrayAllocFirst(ctx, alloc, doc, leafObj)
			if err != nil || len(leaf)%2 != 0 {
				return nil, down, errTreeUnread
			}
			for i := 0; i < len(leaf); i += 2 {
				if !pair(leaf[i], leaf[i+1]) {
					return nil, down, errTreeUnread
				}
			}
		}
		kidsObj, has := dict["Kids"]
		if !has || document.VisitedBefore(kidsObj, visited) {
			return nil, down, nil
		}
		kids, err := resolveArrayAllocFirst(ctx, alloc, doc, kidsObj)
		return kids, down, err
	})
	return err == nil
}

// treeNode is one node of a tree [filterTree] filters.
type treeNode struct {
	obj  ast.PdfObject
	dict ast.PdfDict
	// parent is the index of the node listing this one, and at its place in
	// that node's kids.
	parent, at int
	// kids is what /Kids holds, cloned once a node of it is replaced, and next
	// the place of the kid to visit next.
	kids        ast.PdfArray
	next        int
	kidsChanged bool
	// leaf replaces what the node holds under the leaf key when leafChanged
	// is set.
	leaf        ast.PdfArray
	leafChanged bool
}

// filterTree filters the leaves of the name or number tree rooted at root (ISO
// 32000-1, 7.9.6 and 7.9.7), read from alloc first. filter takes the keys and
// values a node holds under leafKey and returns those to keep and whether they
// differ. Every object that changes is queued in alloc at its own number.
//
// It returns the object to store in the parent in place of root, which differs
// from root only when the root node is written directly in the parent, and
// whether anything was dropped or rewritten.
//
// Nodes keep their shape: only the pairs change. A /Limits left wider than the
// keys that remain still contains every key below it, which is all a lookup
// needs. A node, and a /Kids array written as an object of its own, is read
// once ([document.VisitedBefore]).
//
// # Corpus evidence
//
//   - pdfjs issue18503.pdf: its /ParentTree and /Nums are both direct, and
//     not storing the replacement for a direct node left the tree entirely
//     unpruned: it was filtered and then thrown away.
func filterTree(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, root ast.PdfObject, leafKey ast.PdfName, filter func(pairs ast.PdfArray) (ast.PdfArray, bool)) (ast.PdfObject, bool, error) {
	if root == nil {
		return nil, false, nil
	}
	visited := make(map[int]bool)
	var nodes []treeNode
	err := document.Descend(ctx, ast.PdfArray{root}, -1, func(obj ast.PdfObject, parent int) (ast.PdfArray, int, error) {
		n := treeNode{obj: obj, parent: parent}
		if parent >= 0 {
			n.at = nodes[parent].next
			nodes[parent].next++
		}
		if document.VisitedBefore(obj, visited) {
			return nil, 0, nil
		}
		// Best-effort: a node that does not read ends the branch.
		n.dict, _ = resolveDictAllocFirst(ctx, alloc, doc, obj)
		if n.dict == nil {
			return nil, 0, nil
		}
		if leafObj, has := n.dict[leafKey]; has {
			if leaf, err := resolveArrayAllocFirst(ctx, alloc, doc, leafObj); err == nil {
				if kept, changed := filter(leaf); changed {
					n.leaf, n.leafChanged = kept, true
				}
			}
		}
		if kidsObj, has := n.dict["Kids"]; has && !document.VisitedBefore(kidsObj, visited) {
			if kids, err := resolveArrayAllocFirst(ctx, alloc, doc, kidsObj); err == nil {
				n.kids = kids
			}
		}
		nodes = append(nodes, n)
		return n.kids, len(nodes) - 1, nil
	})
	if err != nil {
		return root, false, err
	}

	// A node comes after the one listing it, so from the last to the first
	// each finds its kids settled.
	changed := false
	for i := len(nodes) - 1; i >= 0; i-- {
		n := &nodes[i]
		changed = changed || n.leafChanged
		direct := false
		var updated ast.PdfDict
		if n.leafChanged {
			direct = storeArray(alloc, n.dict, &updated, leafKey, n.leaf)
		}
		if n.kidsChanged {
			direct = storeArray(alloc, n.dict, &updated, "Kids", n.kids) || direct
		}
		if !direct {
			continue
		}
		if ref, isRef := n.obj.(ast.PdfIndirectRef); isRef {
			alloc.AllocAt(ref.ObjectNum, updated)
			continue
		}
		if n.parent < 0 {
			root = updated
			continue
		}
		above := &nodes[n.parent]
		if !above.kidsChanged {
			above.kids, above.kidsChanged = slices.Clone(above.kids), true
		}
		above.kids[n.at] = updated
	}
	return root, changed, nil
}

// storeArray writes arr as what node holds under key: at its own number when
// the entry is a reference, and otherwise into updated, a copy of node made
// when it is nil. It reports whether it wrote into updated.
func storeArray(alloc *writer.ObjAllocator, node ast.PdfDict, updated *ast.PdfDict, key ast.PdfName, arr ast.PdfArray) bool {
	if ref, isRef := node[key].(ast.PdfIndirectRef); isRef {
		alloc.AllocAt(ref.ObjectNum, arr)
		return false
	}
	if *updated == nil {
		*updated = maps.Clone(node)
	}
	(*updated)[key] = arr
	return true
}

// documentLang is [catalogLang] for doc's catalog as the file holds it, and
// reports whether the catalog holds a /Lang string at all, the empty one
// included.
func documentLang(ctx context.Context, doc *document.Document) (ast.PdfString, string, bool) {
	catalogRef, ok := CatalogRef(ctx, doc)
	if !ok {
		return "", "", false
	}
	catalog, err := CatalogDict(ctx, doc, catalogRef)
	if err != nil {
		return "", "", false
	}
	obj, err := resolveAllocFirst(ctx, nil, doc, catalog["Lang"])
	if err != nil {
		return "", "", false
	}
	s, isString := obj.(ast.PdfString)
	return s, strings.TrimSpace(document.DecodePdfString(s)), isString
}

// catalogLang returns the catalog's /Lang string and the natural language it
// names (ISO 32000-1, 14.9.2.1), "" when it names none.
func catalogLang(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, catalog ast.PdfDict) (ast.PdfString, string) {
	obj, err := resolveAllocFirst(ctx, alloc, doc, catalog["Lang"])
	if err != nil {
		return "", ""
	}
	s, _ := obj.(ast.PdfString)
	return s, strings.TrimSpace(document.DecodePdfString(s))
}
