package mutations

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// ScrubOutlineTitles empties the outline titles that quote one of tokens, and
// returns the object numbers it rewrote, ascending.
//
// Bookmark titles routinely repeat the heading they point at, so a document
// whose page text was cleared can still spell it in the outline panel of every
// viewer that opens it. The outline is rooted at the catalog rather than at a
// page, so this walks the tree from /Outlines rather than page by page.
//
// The title is emptied, not deleted. /Title is required on an outline item
// (ISO 32000-1, Table 153), so removing the entry would leave an item the spec
// does not allow; the leak is the text it carries, not the item itself. The
// bookmark survives, points where it did, and says nothing.
//
// It refuses when an item quoting a token is not an indirect object, reporting
// [ErrOutlineItemNotAddressable]: there is nothing to replace, and passing over
// it would leave the title in the file.
func ScrubOutlineTitles(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	doc *document.Document,
	tokens []string,
) ([]int, error) {
	// Items are rewritten one at a time, so refusing on a later one would
	// otherwise leave the earlier ones queued. Restore is lossless because
	// every edit is a fresh dictionary handed to AllocAt.
	snap := alloc.Snapshot()
	scrubbed, err := scrubOutlineTitles(ctx, alloc, doc, tokens)
	if err != nil {
		alloc.Restore(snap)
		return nil, err
	}
	return scrubbed, nil
}

func scrubOutlineTitles(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	doc *document.Document,
	tokens []string,
) ([]int, error) {
	if slices.Contains(tokens, "") {
		return nil, fmt.Errorf("%w: an empty token matches every title", ErrScanTokenEmpty)
	}
	if len(tokens) == 0 {
		return nil, nil
	}

	// The outline as earlier stages staged it: an outline edit queues a new
	// tree at new object numbers, and walking the source's instead left every
	// title of the staged one in the output.
	catalogRef, ok := CatalogRef(ctx, doc)
	if !ok {
		return nil, nil
	}
	catalog, err := LiveCatalogDict(ctx, alloc, doc, catalogRef)
	if err != nil || catalog == nil {
		return nil, nil //nolint:nilerr // No readable catalog holds no outline to scrub.
	}
	root, err := resolveDictAllocFirst(ctx, alloc, doc, catalog["Outlines"])
	if err != nil || root == nil {
		// No outline tree, so no bookmark can be quoting anything.
		return nil, nil //nolint:nilerr // A deliberate fallback, see above.
	}

	scrubbed := make(map[int]bool)
	err = walkOutline(ctx, alloc, doc, root, func(ref ast.PdfIndirectRef, item ast.PdfDict) error {
		if item == nil {
			// A direct item cannot be replaced, and the walk cannot continue
			// past it either: /Next lives inside it, so every later sibling is
			// reachable only through an item this pass cannot rewrite. Checking
			// only whether this one quotes a token and then returning would end
			// the chain silently, hiding the titles of every sibling behind it.
			// Refusing names the problem instead of reporting a clean outline.
			return fmt.Errorf("%w: a direct item ends the chain", ErrOutlineItemNotAddressable)
		}
		if !outlineTitleQuotes(ctx, alloc, doc, item, tokens) {
			return nil
		}
		newItem := make(ast.PdfDict, len(item))
		maps.Copy(newItem, item)
		// Emptied rather than deleted: /Title is required (ISO 32000-1, Table
		// 153).
		newItem["Title"] = document.EncodePdfString("")
		if !alloc.AllocAt(ref.ObjectNum, newItem) {
			return fmt.Errorf("%w: object %d", ErrOutlineItemNotAddressable, ref.ObjectNum)
		}
		scrubbed[ref.ObjectNum] = true
		return nil
	})
	if err != nil {
		return nil, err
	}

	out := make([]int, 0, len(scrubbed))
	for objNum := range scrubbed {
		out = append(out, objNum)
	}
	sort.Ints(out)
	return out, nil
}

// outlineTitleQuotes reports whether the item's /Title, read from alloc first,
// contains one of tokens.
func outlineTitleQuotes(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, item ast.PdfDict, tokens []string) bool {
	raw, present := item["Title"]
	if !present {
		return false
	}
	resolved, err := resolveAllocFirst(ctx, alloc, doc, raw)
	if err != nil {
		return false
	}
	title, isStr := resolved.(ast.PdfString)
	if !isStr {
		return false
	}
	text := document.DecodePdfString(title)
	for _, tok := range tokens {
		if strings.Contains(text, tok) {
			return true
		}
	}
	return false
}
