package document

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// ResolveNamedDest looks up a named destination by name, searching the [Catalog]
// /Names -> /Dests name tree first, then the legacy /Dests dictionary.
// Returns nil if the destination is not found.
func ResolveNamedDest(ctx context.Context, doc *Document, name string) (ast.PdfArray, error) {
	catalog, err := ResolveCatalog(ctx, doc)
	if err != nil {
		return nil, err
	}

	// Preferred: /Names -> /Dests name tree (PDF 1.2+).
	if namesObj, ok := catalog.Dict["Names"]; ok {
		namesDict, err := ResolveDict(ctx, doc, namesObj)
		if err != nil {
			return nil, err
		}
		if namesDict != nil {
			if destsObj, ok := namesDict["Dests"]; ok {
				result, err := searchNameTree(ctx, doc, destsObj, name)
				if err != nil {
					return nil, err
				}
				if result != nil {
					return result, nil
				}
			}
		}
	}

	// Fallback: legacy /Dests dictionary (PDF 1.1).
	if destsObj, ok := catalog.Dict["Dests"]; ok {
		destsDict, err := ResolveDict(ctx, doc, destsObj)
		if err != nil {
			return nil, err
		}
		if destsDict != nil {
			if destObj, ok := destsDict[ast.PdfName(name)]; ok {
				return ResolveDestValue(ctx, doc, destObj)
			}
		}
	}

	return nil, nil
}

// searchNameTree searches a name tree for the given key. Name trees use /Kids
// for intermediate nodes and /Names for leaf nodes, with optional /Limits [min
// max] arrays for efficient pruning.
//
// A miss is retried with the /Limits ignored. ISO 32000-1, 7.9.6 requires keys
// to be ordered by byte value and every /Limits pair to bound its subtree, and
// producers get it wrong, for instance by sorting on decoded text. Pruning on
// such /Limits can discard the whole tree at the root. The rescan costs a full
// walk only when the fast path already failed.
//
// # Corpus evidence
//
//   - pdfjs issue14864.pdf: sorts by decoded text, so its root claims a maximum
//     of "section*.4" while the subtree holds UTF-16 keys starting 0xFE.
//     Pruning on that discards the whole tree at the root, and with it the
//     destinations of two bookmarks that every other reader resolves.
func searchNameTree(ctx context.Context, doc *Document, nodeObj ast.PdfObject, key string) (ast.PdfArray, error) {
	obj, err := lookupNameTree(ctx, doc, nodeObj, key, true)
	arr, _ := obj.(ast.PdfArray)
	return arr, err
}

// LookupNameTree returns the value the name tree rooted at nodeObj maps key to,
// unresolved, or nil when the tree holds no such key. Keys compare as byte
// strings (ISO 32000-1, 7.9.6), and a miss is retried with the /Limits ignored,
// as in [ResolveNamedDest].
func LookupNameTree(ctx context.Context, doc *Document, nodeObj ast.PdfObject, key string) (ast.PdfObject, error) {
	return lookupNameTree(ctx, doc, nodeObj, key, false)
}

// lookupNameTree searches with the /Limits pruning first and then without it.
// It returns the first value of key, or with dest set the first that is a
// destination, resolved ([ResolveDestValue]). The lookups of a document that
// read a long tree over and over are answered from an index ([treeIndexes]).
func lookupNameTree(ctx context.Context, doc *Document, nodeObj ast.PdfObject, key string, dest bool) (ast.PdfObject, error) {
	if doc.trees.long() {
		return doc.trees.lookupName(ctx, doc, nodeObj, key, dest)
	}
	search := nameSearch{doc: doc, key: key, dest: dest, prune: true}
	defer func() { doc.trees.steps.Add(search.steps) }()
	result, err := search.run(ctx, nodeObj)
	if result != nil || ctx.Err() != nil {
		return result, err
	}
	search.prune = false
	return search.run(ctx, nodeObj)
}

// errFound ends the walk of a search that found its key.
var errFound = errors.New("found")

// readTree reads a name or number tree from its root, the nodes in the order
// the tree lists them, with read, which returns the /Kids of one. It passes over
// what does not read, and returns the first error of read once the rest is
// read; [errFound] and the end of ctx end it at once.
//
// seen holds each node read, and read adds to it each /Kids array written as an
// object of its own: a name or number tree is a strict tree, so a /Kids entry
// reached twice is malformed, and without the guard a node whose /Kids lists
// the same child twice, or a /Kids array whose direct nodes each name it again
// as their own /Kids, fans out 2^depth (a denial of service).
func readTree(ctx context.Context, root ast.PdfObject, read func(node ast.PdfObject, seen map[int]bool) (ast.PdfArray, error)) error {
	seen := make(map[int]bool)
	var damage error
	err := Descend(ctx, ast.PdfArray{root}, struct{}{}, func(node ast.PdfObject, down struct{}) (ast.PdfArray, struct{}, error) {
		if VisitedBefore(node, seen) {
			return nil, down, nil
		}
		kids, err := read(node, seen)
		if err != nil && ctx.Err() == nil && !errors.Is(err, errFound) {
			if damage == nil {
				damage = err
			}
			err = nil
		}
		return kids, down, err
	})
	if err != nil {
		return err
	}
	return damage
}

// nameSearch is the search of [lookupNameTree] for key.
type nameSearch struct {
	doc   *Document
	key   string
	dest  bool
	prune bool
	// steps counts the nodes and the entries read.
	steps int64
}

// run searches the name tree rooted at root.
func (s *nameSearch) run(ctx context.Context, root ast.PdfObject) (ast.PdfObject, error) {
	var found ast.PdfObject
	err := readTree(ctx, root, func(node ast.PdfObject, seen map[int]bool) (kids ast.PdfArray, err error) {
		found, kids, err = s.node(ctx, node, seen)
		if err == nil && found != nil {
			err = errFound
		}
		return kids, err
	})
	if found != nil {
		return found, nil
	}
	return nil, err
}

// node searches one node of the tree. It returns the value when the node holds
// it, and otherwise the /Kids to search next.
func (s *nameSearch) node(ctx context.Context, nodeObj ast.PdfObject, seen map[int]bool) (ast.PdfObject, ast.PdfArray, error) {
	s.steps++
	nodeDict, err := ResolveDict(ctx, s.doc, nodeObj)
	if err != nil || nodeDict == nil {
		return nil, nil, err
	}

	// Check /Limits to prune this branch early.
	if s.prune {
		limits, err := nodeLimits(ctx, s.doc, nodeDict)
		if err != nil || !limits.admit(s.key) {
			return nil, nil, err
		}
	}

	// Intermediate node: its /Kids are searched next.
	if kidsObj, ok := nodeDict["Kids"]; ok {
		if VisitedBefore(kidsObj, seen) {
			return nil, nil, nil
		}
		kidsArr, err := ResolveArray(ctx, s.doc, kidsObj)
		return nil, kidsArr, err
	}

	// Leaf node: scan /Names array (alternating key/value pairs).
	namesArr, err := ResolveArray(ctx, s.doc, nodeDict["Names"])
	if err != nil {
		return nil, nil, err
	}
	for i := 0; i+1 < len(namesArr); i += 2 {
		s.steps++
		entryName := nameTreeKey(ctx, s.doc, namesArr[i])
		// A canceled ctx reads an indirect key as "".
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if entryName != s.key {
			continue
		}
		if !s.dest {
			return namesArr[i+1], nil, nil
		}
		arr, err := ResolveDestValue(ctx, s.doc, namesArr[i+1])
		if arr == nil {
			return nil, nil, err
		}
		return arr, nil, err
	}
	return nil, nil, nil
}

// ResolveDestValue resolves the value a named destination maps to, in the
// /Dests dictionary or the /Names /Dests tree, to its explicit destination
// array (ISO 32000-1, 12.3.2.3). The value may be an array or a dictionary
// holding the array under /D. It returns nil when the value is neither.
func ResolveDestValue(ctx context.Context, doc *Document, obj ast.PdfObject) (ast.PdfArray, error) {
	res, err := ResolveObject(ctx, doc, obj)
	if err != nil {
		return nil, err
	}

	switch v := res.(type) {
	case ast.PdfArray:
		return v, nil
	case ast.PdfDict:
		// Destination dictionaries store the actual array under /D.
		if dObj, ok := v["D"]; ok {
			dArr, err := ResolveArray(ctx, doc, dObj)
			if err != nil {
				return nil, err
			}
			if dArr != nil {
				return dArr, nil
			}
		}
	}

	return nil, nil
}

// ResolveDestinationPage resolves a destination to a 1-based page number,
// returning 0 when no page can be determined.
//
// Per ISO 32000-1, 12.3.2, dest may be an explicit destination array, a name or
// a byte string naming an entry in the /Names /Dests tree or the legacy /Dests
// dictionary, or a dictionary holding the destination under /D. Outline items
// and link annotations share all of these forms, so both go through here.
//
// pageMap maps page object references to 1-based page numbers; build it with
// [BuildPageMap].
//
// # Corpus evidence
//
//   - govdocs/pdf thread_300_300865 and three other govdocs/pdf outlines: wrap the
//     destination in a GoTo action in /Dest, so their bookmarks name no page
//     unless /D is followed.
func ResolveDestinationPage(ctx context.Context, doc *Document, dest ast.PdfObject, pageMap map[ast.PdfIndirectRef]int) int {
	resolved, err := ResolveDestination(ctx, doc, dest)
	if err != nil {
		doc.Logger.Debug("resolving destination object", slog.Any("err", err))
		return 0
	}
	if arr, isArray := resolved.(ast.PdfArray); isArray {
		return pageFromDestArray(arr, pageMap)
	}

	// Named destination: look up in the name tree by raw byte key. Name tree
	// keys are byte strings (ISO 32000-1, 7.9.6); decoding via
	// DecodePdfString would collapse producer-disambiguated destinations like
	// "kid1" and "kid1\x01" onto the same key and the wrong page would surface.
	var name string
	switch v := resolved.(type) {
	case ast.PdfString:
		name = string(v)
	case ast.PdfName:
		name = string(v)
	default:
		return 0
	}

	destArr, err := ResolveNamedDest(ctx, doc, name)
	if err != nil {
		doc.Logger.Debug("resolving named destination", slog.Any("err", err))
		return 0
	}
	if destArr == nil {
		return 0
	}
	return pageFromDestArray(destArr, pageMap)
}

// pageFromDestArray extracts the 1-based page number from a destination array.
// Per ISO 32000-1, 12.3.2.2 the first element is an indirect reference to the
// page object, or a zero-based page number for a destination in a remote
// document.
//
// Deliberate leniency: the integer form is accepted for this document too.
// It is out of place in a same-document destination, but producers write it
// anyway, and pdf.js resolves it the same way, with
// "else if (Number.isInteger(destRef)) { pageNumber = destRef + 1; }" in
// web/pdf_link_service.js. The index is bounded by the page map so a number
// naming no page of this document still reports none.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_300_300254.pdf: sends a link on page 20 to
//     /Dest [19 /XYZ 87 243 0].
func pageFromDestArray(arr ast.PdfArray, pageMap map[ast.PdfIndirectRef]int) int {
	if len(arr) == 0 {
		return 0
	}
	switch first := arr[0].(type) {
	case ast.PdfIndirectRef:
		if page, ok := pageMap[first]; ok {
			return page
		}
		// The generation is not part of what Document.Resolve matches on, so a
		// destination naming a generation the page tree does not use still
		// resolves to that page. BuildPageMap records the zero-generation
		// alias; this covers the other direction, a destination carrying a
		// generation the page does not.
		return pageMap[ast.PdfIndirectRef{ObjectNum: first.ObjectNum}]
	case ast.PdfInt:
		if first < 0 || intconv.Clamp(first) >= len(pageMap) {
			return 0
		}
		return intconv.Clamp(first) + 1
	}
	return 0
}

// nameTreeKey extracts the raw byte-string key from a name tree entry.
// Per ISO 32000-1 §7.9.6, name tree keys are compared as byte strings,
// not as decoded text: lookup is byte-exact. Routing keys through
// [DecodePdfString] would collapse producer-disambiguated entries
// (e.g. "kid1" vs "kid1\x01") onto the same key and the lookup would
// hit the wrong destination.
//
// The key is resolved first because ISO 32000-1, 7.3.10 lets any object be
// written as an indirect reference, and producers do write name tree keys that
// way. Type-switching on the unresolved value yields the empty string for every
// such entry, so no key ever matches.
//
// # Corpus evidence
//
//   - pdfjs issue6204.pdf: writes its /Names array as
//     [18 0 R 11 0 R 19 0 R 13 0 R], with the keys in objects 18 and 19.
//     Type-switching on the unresolved value loses every entry, and with them
//     the destinations of the file's links.
func nameTreeKey(ctx context.Context, doc *Document, obj ast.PdfObject) string {
	resolved, err := ResolveObject(ctx, doc, obj)
	if err != nil {
		doc.Logger.Debug("resolving name tree key", slog.Any("err", err))
		return ""
	}
	switch v := resolved.(type) {
	case ast.PdfString:
		return string(v)
	case ast.PdfName:
		return string(v)
	}
	return ""
}

// VisitedBefore reports whether obj is an indirect object a walk has visited
// already, adding it to visited when it has not. A direct object is never
// visited before: it lives in the one container that spells it out, so only an
// indirect object can be reached twice.
//
// A walk over a tree or a chain of the object graph (a name or number tree,
// a form field tree, an action's /Next tree) marks its node dictionaries and
// also the arrays it descends through, /Kids or /Next: an array written as an
// object of its own can hold direct nodes that each name it again, and walked
// anew wherever it is reached it fans out 2^depth, a denial of service.
func VisitedBefore(obj ast.PdfObject, seen map[int]bool) bool {
	ref, ok := obj.(ast.PdfIndirectRef)
	if !ok {
		return false
	}
	if seen[ref.ObjectNum] {
		return true
	}
	seen[ref.ObjectNum] = true
	return false
}

// WalkNameTree calls leaf with each key and value the name tree rooted at
// nodeObj holds, the value unresolved, in the order the tree lists them (ISO
// 32000-1, 7.9.6, Table 36). A key is its raw bytes, or "" when it does not
// resolve to a string or a name. A key the tree lists twice is passed to leaf
// twice.
//
// Each node, and each /Kids array written as an object of its own, is walked
// once, as in [LookupNameTree], so a cycle, a /Kids entry listed twice or a
// /Kids array that direct nodes name again ends the walk there. /Limits is not
// read: the walk visits every node anyway. A node that does not resolve is
// passed over, and the first one's error returned once the others are read.
func WalkNameTree(ctx context.Context, doc *Document, nodeObj ast.PdfObject, leaf func(key string, value ast.PdfObject)) error {
	return readTree(ctx, nodeObj, func(node ast.PdfObject, seen map[int]bool) (ast.PdfArray, error) {
		return walkNameTreeNode(ctx, doc, node, leaf, seen)
	})
}

// walkNameTreeNode reads one name-tree node for [WalkNameTree] and returns its
// /Kids.
func walkNameTreeNode(ctx context.Context, doc *Document, nodeObj ast.PdfObject, leaf func(key string, value ast.PdfObject), seen map[int]bool) (ast.PdfArray, error) {
	nodeDict, err := ResolveDict(ctx, doc, nodeObj)
	if err != nil {
		return nil, fmt.Errorf("resolving a name tree node: %w", err)
	}

	names, damage := ResolveArray(ctx, doc, nodeDict["Names"])
	if damage != nil {
		damage = fmt.Errorf("resolving a name tree node's /Names: %w", damage)
	}
	for i := 0; i+1 < len(names); i += 2 {
		key := nameTreeKey(ctx, doc, names[i])
		// A canceled ctx reads an indirect key as "".
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		leaf(key, names[i+1])
	}

	kidsObj, ok := nodeDict["Kids"]
	if !ok || VisitedBefore(kidsObj, seen) {
		return nil, damage
	}
	kids, err := ResolveArray(ctx, doc, kidsObj)
	if err != nil && damage == nil {
		damage = fmt.Errorf("resolving a name tree node's /Kids: %w", err)
	}
	return kids, damage
}
