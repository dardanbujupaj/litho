package document

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// LookupNumberTree returns the value the number tree rooted at nodeObj maps key
// to, unresolved, or nil when the tree holds no such key.
//
// A number tree keys by integer and holds its leaves in /Nums as alternating
// key and value entries, with /Kids for intermediate nodes (ISO 32000-1,
// 7.9.7). A page's /StructParents entry is a key into the structure tree's
// /ParentTree, which is what this exists to reach.
//
// /Limits is deliberately not used to prune the walk. Producers get tree bounds
// wrong often enough that [searchNameTree] retries its search with them
// ignored, and a search that reads none cannot be defeated by a bad pair. The
// lookups of a document that read a long tree over and over are answered from
// an index ([treeIndexes]).
func LookupNumberTree(ctx context.Context, doc *Document, nodeObj ast.PdfObject, key int) (ast.PdfObject, error) {
	if doc.trees.long() {
		return doc.trees.lookupNumber(ctx, doc, nodeObj, key)
	}
	var found ast.PdfObject
	var steps int64
	defer func() { doc.trees.steps.Add(steps) }()
	err := readTree(ctx, nodeObj, func(node ast.PdfObject, seen map[int]bool) (ast.PdfArray, error) {
		steps++
		return readNumberTreeNode(ctx, doc, node, seen, func(int) {}, func(k int, value ast.PdfObject) bool {
			steps++
			if k == key {
				found = value
			}
			return found != nil
		})
	})
	if found != nil {
		return found, nil
	}
	return nil, err
}

// WalkNumberTree calls leaf with each key and value the number tree rooted at
// nodeObj holds, the value unresolved, in the order the tree lists them, and
// node with the object number of each indirect object the tree is built from:
// its node dictionaries and each /Kids or /Nums array written as an object of
// its own (ISO 32000-1, 7.9.7, Table 37). A /Nums entry whose key is not an
// integer is skipped, and a key the tree lists twice is passed to leaf twice.
//
// Each node, and each /Kids array written as an object of its own, is walked
// once, as in [LookupNumberTree], so a cycle, a /Kids entry listed twice or a
// /Kids array that direct nodes name again ends the walk there. A node that
// does not resolve is passed over, and the first one's error returned once the
// others are read.
func WalkNumberTree(
	ctx context.Context,
	doc *Document,
	nodeObj ast.PdfObject,
	node func(num int),
	leaf func(key int, value ast.PdfObject),
) error {
	return readTree(ctx, nodeObj, func(obj ast.PdfObject, seen map[int]bool) (ast.PdfArray, error) {
		if ref, ok := obj.(ast.PdfIndirectRef); ok {
			node(ref.ObjectNum)
		}
		return readNumberTreeNode(ctx, doc, obj, seen, node, func(key int, value ast.PdfObject) bool {
			leaf(key, value)
			return false
		})
	})
}

// readNumberTreeNode reads one number-tree node for [LookupNumberTree] and
// [WalkNumberTree] and returns its /Kids. leaf ends the walk by returning true.
// A malformed node may hold both /Nums and /Kids, the leaves read first.
func readNumberTreeNode(ctx context.Context, doc *Document, nodeObj ast.PdfObject, seen map[int]bool, node func(num int), leaf func(key int, value ast.PdfObject) bool) (ast.PdfArray, error) {
	nodeDict, err := ResolveDict(ctx, doc, nodeObj)
	if err != nil {
		return nil, fmt.Errorf("resolving a number tree node: %w", err)
	}

	var damage error
	if numsObj, ok := nodeDict["Nums"]; ok {
		if ref, isRef := numsObj.(ast.PdfIndirectRef); isRef {
			node(ref.ObjectNum)
		}
		nums, err := ResolveArray(ctx, doc, numsObj)
		if err != nil {
			damage = fmt.Errorf("resolving a number tree node's /Nums: %w", err)
		}
		for i := 0; i+1 < len(nums); i += 2 {
			// Table 37 keys a number tree by integer, so a null, which
			// ResolveInt reads as 0, names no key either.
			k, err := ResolveObject(ctx, doc, nums[i])
			// A canceled ctx fails an indirect key, which would drop its entry.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if err != nil {
				doc.Logger.Debug("resolving number tree key", slog.Any("err", err))
				continue
			}
			if key, ok := k.(ast.PdfInt); ok && leaf(intconv.Clamp(key), nums[i+1]) {
				return nil, errFound
			}
		}
	}

	kidsObj, ok := nodeDict["Kids"]
	if !ok || VisitedBefore(kidsObj, seen) {
		return nil, damage
	}
	if ref, isRef := kidsObj.(ast.PdfIndirectRef); isRef {
		node(ref.ObjectNum)
	}
	kids, err := ResolveArray(ctx, doc, kidsObj)
	if err != nil && damage == nil {
		damage = fmt.Errorf("resolving a number tree node's /Kids: %w", err)
	}
	return kids, damage
}
