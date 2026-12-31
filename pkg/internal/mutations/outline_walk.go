package mutations

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// walkOutline calls visit with each item under root, the outline dictionary,
// once: an item, its children, then the item after it (ISO 32000-1, 12.3.3).
// Items are read from alloc first, as earlier stages staged them. An error of
// visit, or the end of ctx, ends the walk and is returned.
//
// The items of a level are a chain doubly linked by /Next and /Prev, with
// /First and /Last of the node above naming its ends (Tables 152 and 153). The
// walk takes it from /First. When an item on the way does not resolve, the items
// after it are out of reach through /Next but not out of the output: the rewrite
// writes the unresolvable item as null and copies the rest, reached from /Last.
// So the chain is then taken again from /Last through /Prev, up to the items the
// first pass reached.
//
// A direct item, which ISO 32000-1 does not allow, ends its chain: no edit can
// replace it. visit is called for it with a zero reference and a nil item.
//
// The levels above the item being read are kept in a slice rather than on the
// goroutine stack: the file sets how deep they nest.
func walkOutline(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	doc *document.Document,
	root ast.PdfDict,
	visit func(ref ast.PdfIndirectRef, item ast.PdfDict) error,
) error {
	type chain struct {
		item ast.PdfObject // the next item to read
		link ast.PdfName   // the entry leading to the one after it
		last ast.PdfObject // the end to take the chain from when it breaks
	}
	visited := make(map[int]bool)
	left := []chain{{root["First"], "Next", root["Last"]}}
	for len(left) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		top := &left[len(left)-1]
		var item ast.PdfDict
		ref, isRef := top.item.(ast.PdfIndirectRef)
		if isRef {
			if document.VisitedBefore(ref, visited) {
				left = left[:len(left)-1]
				continue
			}
			var err error
			if item, err = resolveDictAllocFirst(ctx, alloc, doc, ref); err != nil {
				item = nil // An unresolvable item is null (ISO 32000-1, 7.3.10).
			}
		} else {
			switch top.item.(type) {
			case nil, ast.PdfNull:
				left = left[:len(left)-1]
				continue
			case ast.PdfDict:
				if err := visit(ast.PdfIndirectRef{}, nil); err != nil {
					return err
				}
				left = left[:len(left)-1]
				continue
			}
			// A number or a name is no item: it holds no title and no link, so
			// it breaks the chain the way an unresolvable item does.
		}
		if item == nil {
			top.item, top.link, top.last = top.last, "Prev", nil
			continue
		}
		if err := visit(ref, item); err != nil {
			return err
		}
		top.item = item[top.link]
		if first := item["First"]; first != nil {
			left = append(left, chain{first, "Next", item["Last"]})
		}
	}
	return nil
}

// outlineRefused reports whether err, returned by reading the outline of a
// document, refuses one that is sound: passing over it, as a damaged one is,
// would lose its items without a word.
func outlineRefused(err error) bool {
	return limits.Field(err) != "" || document.IsTreeTooDeep(err)
}
