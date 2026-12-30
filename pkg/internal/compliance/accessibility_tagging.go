package compliance

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// parentTreeMCIDReach maps each MCID the ParentTree entry of holder's
// /StructParents names (a page's, or a form XObject's) to whether the
// structure element it names reaches the structure tree root, in the sense of
// [structElemReachesRoot]. An MCID the entry does not name is absent from the
// map. complete is false when the tree was not read whole, and then an absent
// MCID is no evidence the file maps nothing. known is [structElemReachesRoot]'s.
func parentTreeMCIDReach(ctx context.Context, doc *document.Document, treeRoot, holder ast.PdfDict, known map[int]bool) (reach map[int]bool, complete bool) {
	reach = make(map[int]bool)
	entries, complete := parentTreeEntries(ctx, doc, treeRoot["ParentTree"], holder)
	for mcid, elem := range entries {
		if !isNullObject(elem) {
			reach[mcid] = structElemReachesRoot(ctx, doc, elem, known)
		}
	}
	return reach, complete
}

// structParentEntry returns the ParentTree entry the /StructParent of holder
// names (ISO 32000-1, 14.7.4.4), unresolved, and whether the tree was read
// whole: a nil entry is an absent key only when complete is true.
func structParentEntry(ctx context.Context, doc *document.Document, treeRoot, holder ast.PdfDict) (elem ast.PdfObject, complete bool) {
	raw, ok := holder["StructParent"]
	key, err := document.ResolveInt(ctx, doc, raw)
	if !ok || err != nil {
		return nil, true
	}
	return parentTreeValue(ctx, doc, treeRoot["ParentTree"], intconv.Clamp(key))
}

// structElemReachesRoot reports whether climbing /P from elem reaches a
// dictionary whose /Type is /StructTreeRoot. It mirrors veraPDF's
// GFSEGroupedContent.isTaggedContent: the root is recognised by its /Type, a
// missing or non-dictionary /P ends the climb, and an object met twice is a
// loop that ends it too. known keeps the answer of each element climbed
// ([climbParents]).
func structElemReachesRoot(ctx context.Context, doc *document.Document, elem ast.PdfObject, known map[int]bool) bool {
	return climbParents(ctx, doc, known, elem, func(d ast.PdfDict) (root, ok bool) {
		typ, _ := document.ResolveName(ctx, doc, d["Type"])
		return typ == "StructTreeRoot", typ == "StructTreeRoot"
	}, false)
}

// mcidValue returns the marked-content identifier obj holds, as veraPDF's
// GFOpMarkedContent.getMCID reads it: the /MCID entry counts only as an
// integer (getAttribute(MCID, COS_INTEGER)), so an /MCID written as null, a
// name or a real is no identifier and tags nothing (ISO 32000-1, 14.7.4.2
// makes it an integer). Measured on each under PDF/UA-1 and PDF/UA-2.
func mcidValue(ctx context.Context, doc *document.Document, obj ast.PdfObject) (int, bool) {
	resolved, err := document.ResolveObject(ctx, doc, obj)
	if err != nil {
		return 0, false
	}
	n, ok := resolved.(ast.PdfInt)
	return intconv.Clamp(n), ok
}

// isNullObject reports whether obj is a PDF null (or Go nil).
func isNullObject(obj ast.PdfObject) bool {
	if obj == nil {
		return true
	}
	_, isNull := obj.(ast.PdfNull)
	return isNull
}
