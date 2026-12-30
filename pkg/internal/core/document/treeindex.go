package document

import (
	"context"
	"log/slog"
	"reflect"
	"sync"
	"sync/atomic"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// maxLookupSteps is how many tree nodes and entries the lookups of a document
// read before [treeIndexes] answers them. A lookup reads up to the whole tree,
// so as many lookups as the tree has nodes cost the square of them. Few
// documents reach it, and the others keep no index in memory.
const maxLookupSteps = 1 << 16

// maxTreeIndexes is how many trees of a kind a document keeps an index of. A
// catalog has one tree for each, /Dests, /EmbeddedFiles or /ParentTree, and a
// document read with edits staged can hold a second version of one.
const maxTreeIndexes = 4

// treeIndexes answers the name and number tree lookups of a document from an
// index of each tree once they have read [maxLookupSteps]. The zero value is
// ready, and it is safe for concurrent use.
type treeIndexes struct {
	steps   atomic.Int64
	mu      sync.Mutex
	names   []*nameIndex
	numbers []*numberIndex
}

// long reports whether the lookups read enough to answer the next from an
// index.
func (t *treeIndexes) long() bool { return t.steps.Load() > maxLookupSteps }

// indexRoot is the root of an indexed tree as its parent holds it.
type indexRoot struct{ obj ast.PdfObject }

// is reports whether obj is the same root: the same reference, or a direct
// dictionary of the same content, which an object parsed again holds anew.
func (r indexRoot) is(obj ast.PdfObject) bool {
	held, isDict := r.obj.(ast.PdfDict)
	dict, bothDicts := obj.(ast.PdfDict)
	if !isDict || !bothDicts {
		return !isDict && !bothDicts && reflect.DeepEqual(r.obj, obj)
	}
	return reflect.ValueOf(held).UnsafePointer() == reflect.ValueOf(dict).UnsafePointer() || reflect.DeepEqual(held, dict)
}

// keepIndex adds index to list, in place of the oldest when it is full.
func keepIndex[T any](list []T, index T) []T {
	if len(list) == maxTreeIndexes {
		list = list[1:]
	}
	return append(list, index)
}

// nameIndex is what a name tree maps each key to.
type nameIndex struct {
	indexRoot
	// values holds the values of a key in the order a search meets them: those
	// the /Limits above admit, then the others, which only a search that
	// ignores the /Limits finds.
	values map[string][]ast.PdfObject
	// dests holds the destination the values of a key resolved to once asked,
	// nil when none of them is one.
	dests map[string]ast.PdfArray
	// err is the first error the tree gave, returned for a key not found: a
	// search ends there, and may miss what the index holds.
	err error
}

// name returns the index of the name tree rooted at root, built when there is
// none. t.mu is held.
func (t *treeIndexes) name(ctx context.Context, doc *Document, root ast.PdfObject) (*nameIndex, error) {
	for _, index := range t.names {
		if index.is(root) {
			return index, nil
		}
	}
	index := &nameIndex{indexRoot: indexRoot{root}, values: make(map[string][]ast.PdfObject), dests: make(map[string]ast.PdfArray)}
	late := make(map[string][]ast.PdfObject)
	fail := func(err error) {
		if index.err == nil {
			index.err = err
		}
	}
	seen := make(map[int]bool)
	err := Descend(ctx, ast.PdfArray{root}, nameLimits{}, func(node ast.PdfObject, above nameLimits) (ast.PdfArray, nameLimits, error) {
		if VisitedBefore(node, seen) {
			return nil, above, nil
		}
		dict, err := ResolveDict(ctx, doc, node)
		if err != nil || dict == nil {
			fail(err)
			return nil, above, ctx.Err()
		}
		own, err := nodeLimits(ctx, doc, dict)
		if err != nil {
			fail(err)
		}
		within := above.and(own)
		if kidsObj, ok := dict["Kids"]; ok {
			if VisitedBefore(kidsObj, seen) {
				return nil, above, nil
			}
			kids, err := ResolveArray(ctx, doc, kidsObj)
			fail(err)
			return kids, within, ctx.Err()
		}
		names, err := ResolveArray(ctx, doc, dict["Names"])
		fail(err)
		for i := 0; i+1 < len(names); i += 2 {
			key := nameTreeKey(ctx, doc, names[i])
			if within.admit(key) {
				index.values[key] = append(index.values[key], names[i+1])
			} else {
				late[key] = append(late[key], names[i+1])
			}
		}
		return nil, above, ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	for key, values := range late {
		index.values[key] = append(index.values[key], values...)
	}
	t.names = keepIndex(t.names, index)
	return index, nil
}

// lookupName is [lookupNameTree] from the index of the tree.
func (t *treeIndexes) lookupName(ctx context.Context, doc *Document, root ast.PdfObject, key string, dest bool) (ast.PdfObject, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	index, err := t.name(ctx, doc, root)
	if err != nil {
		return nil, err
	}
	values := index.values[key]
	if !dest {
		if len(values) == 0 {
			return nil, index.err
		}
		return values[0], nil
	}
	if arr, known := index.dests[key]; known {
		if arr == nil {
			return nil, index.err
		}
		return arr, nil
	}
	for _, value := range values {
		arr, err := ResolveDestValue(ctx, doc, value)
		if err != nil {
			return nil, err
		}
		if arr != nil {
			index.dests[key] = arr
			return arr, nil
		}
	}
	index.dests[key] = nil
	return nil, index.err
}

// nameLimits is the range of keys the /Limits of a name tree node, and of those
// above it, admit. The zero value admits every key.
type nameLimits struct {
	set       bool
	low, high string
}

// nodeLimits reads the /Limits of the name tree node dict, which bound nothing
// when they are not two strings.
func nodeLimits(ctx context.Context, doc *Document, dict ast.PdfDict) (nameLimits, error) {
	limitsObj, ok := dict["Limits"]
	if !ok {
		return nameLimits{}, nil
	}
	arr, err := ResolveArray(ctx, doc, limitsObj)
	if err != nil || len(arr) < 2 {
		return nameLimits{}, err
	}
	low, high := nameTreeKey(ctx, doc, arr[0]), nameTreeKey(ctx, doc, arr[1])
	return nameLimits{set: low != "" && high != "", low: low, high: high}, nil
}

// and returns the range both l and other admit.
func (l nameLimits) and(other nameLimits) nameLimits {
	if !l.set {
		return other
	}
	if !other.set {
		return l
	}
	return nameLimits{set: true, low: max(l.low, other.low), high: min(l.high, other.high)}
}

// admit reports whether the range holds key.
func (l nameLimits) admit(key string) bool {
	return !l.set || l.low <= key && key <= l.high
}

// numberIndex is what a number tree maps each key to, as [nameIndex] is.
type numberIndex struct {
	indexRoot
	values map[int]ast.PdfObject
	err    error
}

// number returns the index of the number tree rooted at root, built when there
// is none. t.mu is held.
func (t *treeIndexes) number(ctx context.Context, doc *Document, root ast.PdfObject) (*numberIndex, error) {
	for _, index := range t.numbers {
		if index.is(root) {
			return index, nil
		}
	}
	index := &numberIndex{indexRoot: indexRoot{root}, values: make(map[int]ast.PdfObject)}
	fail := func(err error) {
		if index.err == nil {
			index.err = err
		}
	}
	seen := make(map[int]bool)
	err := Descend(ctx, ast.PdfArray{root}, struct{}{}, func(node ast.PdfObject, down struct{}) (ast.PdfArray, struct{}, error) {
		if VisitedBefore(node, seen) {
			return nil, down, nil
		}
		dict, err := ResolveDict(ctx, doc, node)
		if err != nil || dict == nil {
			fail(err)
			return nil, down, ctx.Err()
		}
		nums, err := ResolveArray(ctx, doc, dict["Nums"])
		fail(err)
		for i := 0; i+1 < len(nums); i += 2 {
			k, err := ResolveInt(ctx, doc, nums[i])
			if err != nil {
				doc.Logger.Debug("resolving number tree key", slog.Any("err", err))
				continue
			}
			if key := intconv.Clamp(k); index.values[key] == nil {
				index.values[key] = nums[i+1]
			}
		}
		kidsObj, ok := dict["Kids"]
		if !ok || VisitedBefore(kidsObj, seen) {
			return nil, down, ctx.Err()
		}
		kids, err := ResolveArray(ctx, doc, kidsObj)
		fail(err)
		return kids, down, ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	t.numbers = keepIndex(t.numbers, index)
	return index, nil
}

// lookupNumber is [LookupNumberTree] from the index of the tree.
func (t *treeIndexes) lookupNumber(ctx context.Context, doc *Document, root ast.PdfObject, key int) (ast.PdfObject, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	index, err := t.number(ctx, doc, root)
	if err != nil {
		return nil, err
	}
	if value := index.values[key]; value != nil {
		return value, nil
	}
	return nil, index.err
}
