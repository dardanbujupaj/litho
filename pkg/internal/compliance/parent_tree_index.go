package compliance

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/intconv"
)

// parentTreeValue returns the value the structure parent tree, written as
// tree, holds for key (ISO 32000-1, 14.7.4.4), unresolved, or nil when it holds
// none. complete is false when ctx ended the read, and then a nil value is no
// evidence the file maps nothing.
func parentTreeValue(ctx context.Context, doc *document.Document, tree ast.PdfObject, key int) (value ast.PdfObject, complete bool) {
	// A node that does not read maps nothing.
	value, _ = document.LookupNumberTree(ctx, doc, tree, key)
	return value, value != nil || ctx.Err() == nil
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
