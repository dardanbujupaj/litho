package document

import (
	"context"
	"errors"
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
	seen := make(map[int]bool)
	var found ast.PdfObject
	var steps int64
	defer func() { doc.trees.steps.Add(steps) }()
	err := Descend(ctx, ast.PdfArray{nodeObj}, struct{}{}, func(node ast.PdfObject, down struct{}) (ast.PdfArray, struct{}, error) {
		if VisitedBefore(node, seen) {
			return nil, down, nil
		}
		var kids ast.PdfArray
		var err error
		found, kids, err = searchNumberTreeNode(ctx, doc, node, key, seen, &steps)
		if err == nil && found != nil {
			err = errFound
		}
		return kids, down, err
	})
	if err != nil && !errors.Is(err, errFound) {
		return nil, err
	}
	return found, nil
}

// searchNumberTreeNode searches one number-tree node for key. It returns the
// value when the node holds it, and otherwise the /Kids to search next.
//
// seen visits each node, and each /Kids array written as an object of its own,
// once: a number tree is a strict tree, so a /Kids entry reached twice is
// malformed, and without the guard a node whose /Kids lists the same child
// twice, or a /Kids array whose direct nodes each name it again as their own
// /Kids, fans out 2^depth on a key that is absent, which is a denial of
// service ([VisitedBefore]). steps counts the nodes and the entries read.
func searchNumberTreeNode(ctx context.Context, doc *Document, nodeObj ast.PdfObject, key int, seen map[int]bool, steps *int64) (ast.PdfObject, ast.PdfArray, error) {
	*steps++
	nodeDict, err := ResolveDict(ctx, doc, nodeObj)
	if err != nil || nodeDict == nil {
		return nil, nil, err
	}

	// A node may carry both /Nums and /Kids in a malformed file. Read the
	// leaves first: a direct hit needs no descent.
	if numsObj, ok := nodeDict["Nums"]; ok {
		nums, numsErr := ResolveArray(ctx, doc, numsObj)
		if numsErr != nil {
			return nil, nil, numsErr
		}
		*steps += int64(len(nums) / 2)
		for i := 0; i+1 < len(nums); i += 2 {
			k, kErr := ResolveInt(ctx, doc, nums[i])
			// A canceled ctx fails an indirect key, which would read as a miss.
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			if kErr != nil {
				doc.Logger.Debug("resolving number tree key", slog.Any("err", kErr))
				continue
			}
			if intconv.Clamp(k) == key {
				return nums[i+1], nil, nil
			}
		}
	}

	kidsObj, ok := nodeDict["Kids"]
	if !ok || VisitedBefore(kidsObj, seen) {
		return nil, nil, nil
	}
	kids, err := ResolveArray(ctx, doc, kidsObj)
	return nil, kids, err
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
// does not resolve reports its error.
func WalkNumberTree(
	ctx context.Context,
	doc *Document,
	nodeObj ast.PdfObject,
	node func(num int),
	leaf func(key int, value ast.PdfObject),
) error {
	seen := make(map[int]bool)
	return Descend(ctx, ast.PdfArray{nodeObj}, struct{}{}, func(obj ast.PdfObject, down struct{}) (ast.PdfArray, struct{}, error) {
		if VisitedBefore(obj, seen) {
			return nil, down, nil
		}
		if ref, ok := obj.(ast.PdfIndirectRef); ok {
			node(ref.ObjectNum)
		}
		kids, err := walkNumberTreeNode(ctx, doc, obj, node, leaf, seen)
		return kids, down, err
	})
}

// walkNumberTreeNode reads one number-tree node for [WalkNumberTree] and
// returns its /Kids.
func walkNumberTreeNode(
	ctx context.Context,
	doc *Document,
	nodeObj ast.PdfObject,
	node func(num int),
	leaf func(key int, value ast.PdfObject),
	seen map[int]bool,
) (ast.PdfArray, error) {
	nodeDict, err := ResolveDict(ctx, doc, nodeObj)
	if err != nil {
		return nil, fmt.Errorf("resolving a number tree node: %w", err)
	}
	if nodeDict == nil {
		return nil, nil
	}

	if numsObj, ok := nodeDict["Nums"]; ok {
		if ref, isRef := numsObj.(ast.PdfIndirectRef); isRef {
			node(ref.ObjectNum)
		}
		nums, err := ResolveArray(ctx, doc, numsObj)
		if err != nil {
			return nil, fmt.Errorf("resolving a number tree node's /Nums: %w", err)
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
			if key, ok := k.(ast.PdfInt); ok {
				leaf(intconv.Clamp(key), nums[i+1])
			}
		}
	}

	kidsObj, ok := nodeDict["Kids"]
	if !ok || VisitedBefore(kidsObj, seen) {
		return nil, nil
	}
	if ref, isRef := kidsObj.(ast.PdfIndirectRef); isRef {
		node(ref.ObjectNum)
	}
	kids, err := ResolveArray(ctx, doc, kidsObj)
	if err != nil {
		return nil, fmt.Errorf("resolving a number tree node's /Kids: %w", err)
	}
	return kids, nil
}
