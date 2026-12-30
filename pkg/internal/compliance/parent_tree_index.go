package compliance

import (
	"context"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/intconv"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// walkNumberTree calls entry with each key and value of the number tree whose
// root is node, the value unresolved, until entry returns false: a node's /Nums
// before its /Kids, in the order the tree lists them (ISO 32000-1, 7.9.7, Table
// 37). A key past the int range is clamped, and an entry with no integer key or
// no value is passed over. Each node, and each /Kids array written as an object
// of its own, whose direct nodes can each name it again, is read once. It
// returns false when entry did, or when ctx ended the walk.
func walkNumberTree(ctx context.Context, doc *document.Document, node ast.PdfDict, entry func(key int, value ast.PdfObject) bool) bool {
	seen := make(map[int]bool)
	return treewalk.Walk(ctx, func(s *treewalk.Stack[ast.PdfObject], obj ast.PdfObject) bool {
		if document.VisitedBefore(obj, seen) {
			return true
		}
		node, err := document.ResolveDict(ctx, doc, obj)
		if err != nil || node == nil {
			return true
		}
		if nums, err := document.ResolveArray(ctx, doc, node["Nums"]); err == nil {
			for i := 0; i+1 < len(nums); i += 2 {
				k, err := document.ResolveInt(ctx, doc, nums[i])
				if err != nil || nums[i+1] == nil {
					continue
				}
				if !entry(intconv.Clamp(k), nums[i+1]) {
					return false
				}
			}
		}
		if kids := node["Kids"]; kids != nil && !document.VisitedBefore(kids, seen) {
			if arr, err := document.ResolveArray(ctx, doc, kids); err == nil {
				s.Push(arr...)
			}
		}
		return true
	}, ast.PdfObject(node))
}

// numberTreeValues reads the values of the number tree whose root is node, the
// first one of each key [walkNumberTree] meets, which is the one a lookup of
// the key returns. It returns nil when ctx ended the read.
func numberTreeValues(ctx context.Context, doc *document.Document, node ast.PdfDict) map[int]ast.PdfObject {
	values := make(map[int]ast.PdfObject)
	if !walkNumberTree(ctx, doc, node, func(key int, value ast.PdfObject) bool {
		if values[key] == nil {
			values[key] = value
		}
		return true
	}) {
		return nil
	}
	return values
}

// parentTreeValue returns the value the structure parent tree, written as
// tree, holds for key (ISO 32000-1, 14.7.4.4), unresolved, or nil when it holds
// none. complete is false when ctx ended the read, and then a nil value is no
// evidence the file maps nothing. A validation run reads a tree once for every
// key ([parentTreeValues]): a lookup reads it from its root, and on a file of
// 64,000 annotations one for each was 17 million object lookups.
func parentTreeValue(ctx context.Context, doc *document.Document, tree ast.PdfObject, key int) (value ast.PdfObject, complete bool) {
	root, err := document.ResolveDict(ctx, doc, tree)
	if err != nil || root == nil {
		return nil, true
	}
	if values := parentTreeValues(ctx, doc, tree, root); values != nil {
		return values[key], true
	}
	complete = walkNumberTree(ctx, doc, root, func(k int, v ast.PdfObject) bool {
		if k == key {
			value = v
		}
		return k != key
	})
	return value, complete || value != nil
}

// parentTreeEntries is [parentTreeValue] for the entry of a page or a form
// XObject, holder, whose /StructParents names an array indexed by
// marked-content identifier. A holder that names none has none, which is an
// answer: nothing owns its marked content.
func parentTreeEntries(ctx context.Context, doc *document.Document, tree ast.PdfObject, holder ast.PdfDict) (entries ast.PdfArray, complete bool) {
	raw, ok := holder["StructParents"]
	key, err := document.ResolveInt(ctx, doc, raw)
	if !ok || err != nil {
		return nil, true
	}
	value, complete := parentTreeValue(ctx, doc, tree, intconv.Clamp(key))
	entries, _ = document.ResolveArray(ctx, doc, value) // A value that is no array maps nothing.
	return entries, complete
}

// parentTreeIndexes holds the structure parent trees a validation run has
// read whole, by the object number of the tree's root, for the check groups to
// share. A group that asks for a tree another is reading waits for that read.
type parentTreeIndexes struct {
	doc *document.Document

	mu    sync.Mutex
	trees map[int]*parentTreeEntry
}

// parentTreeEntry is one tree of [parentTreeIndexes], read at most once.
type parentTreeEntry struct {
	once   sync.Once
	values map[int]ast.PdfObject // nil when the read did not end: ctx was done
}

// parentTreeIndexesKey is the context key a validation run hands its
// [parentTreeIndexes] to the check groups with.
type parentTreeIndexesKey struct{}

// withParentTreeIndexes returns ctx carrying an empty set of structure parent
// tree indexes for the validation run of doc.
func withParentTreeIndexes(ctx context.Context, doc *document.Document) context.Context {
	return context.WithValue(ctx, parentTreeIndexesKey{}, &parentTreeIndexes{doc: doc, trees: make(map[int]*parentTreeEntry)})
}

// parentTreeValues returns the values of the number tree whose root is the
// indirect object ref and resolves to root, read on the first call of the
// validation run ctx carries, or nil when ctx carries no run of doc, root is
// written directly or the read did not end.
func parentTreeValues(ctx context.Context, doc *document.Document, ref ast.PdfObject, root ast.PdfDict) map[int]ast.PdfObject {
	set, _ := ctx.Value(parentTreeIndexesKey{}).(*parentTreeIndexes)
	r, ok := ref.(ast.PdfIndirectRef)
	if set == nil || set.doc != doc || !ok {
		return nil
	}
	set.mu.Lock()
	entry := set.trees[r.ObjectNum]
	if entry == nil {
		entry = &parentTreeEntry{}
		set.trees[r.ObjectNum] = entry
	}
	set.mu.Unlock()
	entry.once.Do(func() { entry.values = numberTreeValues(ctx, doc, root) })
	return entry.values
}
