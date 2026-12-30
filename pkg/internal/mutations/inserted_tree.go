package mutations

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// insertSource is what the insertions of a run hold of a document they take
// pages from: what each reads of the whole of it, and the copies of its objects.
type insertSource struct {
	document *SplitSource
	copies   *sourceCopies
	media    *document.MediaBoxDefault
}

// insertSource returns what the run holds of srcDoc, whose pages are srcPages,
// for insertions into doc.
func (r *EditRun) insertSource(doc, srcDoc *document.Document, srcPages []*document.Page) *insertSource {
	src := r.inserted[srcDoc]
	if src == nil {
		src = &insertSource{
			document: NewSplitSource(srcDoc, srcPages),
			copies:   newSourceCopies(srcDoc),
			// A copied page with no media box a viewer uses is sized from the
			// pages of both documents, as the source reads it. The caller's
			// default page size is the write's, which runs later: a page no
			// size of the two documents holds is left to it (see
			// [document.MediaBoxDefault.DerivedOnly]).
			media: &document.MediaBoxDefault{Docs: []*document.Document{doc, srcDoc}, DerivedOnly: true},
		}
		r.inserted[srcDoc] = src
	}
	return src
}

// copyPlan is [pageCopyPlan] for pages of the source, kept holding the object
// numbers of all those the insertion takes. Reading the whole document into an
// index ([SplitSource.copyPlan]) costs more than one plan does, so the first
// goes without.
func (s *insertSource) copyPlan(ctx context.Context, pages []*document.Page, kept map[int]bool, marking bakeMarking) (overrides map[int]ast.PdfObject, late func(int) (ast.PdfObject, bool), structs *structSource, err error) {
	if s.copies.empty() {
		overrides, structs, err = pageCopyPlan(ctx, s.document.doc, s.document.pages, pages, s.document.leftOut(kept), marking)
		return overrides, nil, structs, err
	}
	return s.document.copyPlan(ctx, s.document.doc, pages, kept, marking)
}

// insertedTree is the page tree of the document a run edits once an insertion
// flattened it, with what each insertion adds to and [EditRun.Settle] writes
// once: the page labels and the structure tree. No other edit of a run changes
// which pages the document holds, or reads what the tree holds open.
type insertedTree struct {
	catalogRef ast.PdfIndirectRef
	pagesRef   ast.PdfIndirectRef
	// pages lists the pages in order, and kids is the /Kids array that names
	// them.
	pages []ast.PdfIndirectRef
	kids  ast.PdfArray
	// held holds the object numbers of the pages the tree listed before the
	// first insertion.
	held map[int]bool
	// asRead is set while pages are the Reader's own.
	asRead bool

	// labels holds the label each of pages displays, once labeled says that the
	// document or one of the sources states labels.
	labels  []pageLabel
	labeled bool

	// structs is the structure tree the inserted pages join, nil when the
	// document has none that can be extended whole. carried is set once one
	// brought its structure into it.
	structs *structOutput
	carried bool
	// tagged is set when the document has a structure tree, one that cannot be
	// extended included, and extendable is false for such a one.
	tagged     bool
	extendable bool
}

// insertedTree returns the tree the run holds open for doc, whose Reader's
// pages are readerPages, and opens it when no insertion has.
//
// The document's pages are the ones an earlier deletion or insertion staged,
// when one did (see [stagedPageKids]).
func (r *EditRun) insertedTree(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, catalogRef ast.PdfIndirectRef, readerPages []*document.Page) (*insertedTree, error) {
	if r.tree != nil {
		return r.tree, nil
	}
	catalog := ResolveFromAllocOrDoc(ctx, alloc, doc, catalogRef)
	if catalog == nil {
		return nil, fmt.Errorf("resolving catalog dict")
	}
	t := &insertedTree{catalogRef: catalogRef}
	var err error
	t.structs, t.extendable, err = newTargetStructOutput(ctx, alloc, doc, catalogRef)
	if err != nil {
		return nil, fmt.Errorf("reading the target's structure tree: %w", err)
	}
	t.tagged = t.structs != nil || !t.extendable

	pagesObj, ok := catalog["Pages"]
	if !ok {
		return nil, fmt.Errorf("catalog missing /Pages")
	}
	if t.pagesRef, ok = pagesObj.(ast.PdfIndirectRef); !ok {
		return nil, fmt.Errorf("/Pages is not an indirect reference")
	}

	staged, ok := stagedPageKids(ctx, alloc, doc)
	if ok {
		t.pages = staged
	} else {
		t.asRead = true
		t.pages = make([]ast.PdfIndirectRef, len(readerPages))
		for i, page := range readerPages {
			t.pages[i] = page.Ref
		}
	}
	t.kids = make(ast.PdfArray, len(t.pages))
	t.held = make(map[int]bool, len(t.pages))
	for i, ref := range t.pages {
		t.kids[i] = ref
		t.held[ref.ObjectNum] = true
	}

	byPage, stated, err := livePageLabels(ctx, alloc, doc, catalogRef, t.pages)
	if err != nil {
		return nil, err
	}
	if stated {
		t.label(byPage)
	}
	r.tree = t
	return t, nil
}

// label gives each page the label byPage holds for its object number.
func (t *insertedTree) label(byPage map[int]pageLabel) {
	t.labeled = true
	t.labels = make([]pageLabel, len(t.pages))
	for i, ref := range t.pages {
		t.labels[i] = byPage[ref.ObjectNum]
	}
}

// place returns the index pages inserted at pos go to, pos naming a place among
// readerPages: before the first of them from pos on that the document still
// holds, and after its last page when there is none.
func (t *insertedTree) place(readerPages []*document.Page, pos int) int {
	if t.asRead {
		return pos
	}
	for _, page := range readerPages[pos:] {
		if !t.held[page.Ref.ObjectNum] {
			continue
		}
		for i, ref := range slices.Backward(t.pages) {
			if ref.ObjectNum == page.Ref.ObjectNum {
				return i
			}
		}
	}
	return len(t.pages)
}

// insert puts copied, the copies of pages of a source, at index at. Their
// labels are those source gives the pages at its 0-based indices.
//
// Each page keeps the label it displayed in its document, the pages of a
// document stating no labels showing their page numbers in it, unless neither
// states any.
func (t *insertedTree) insert(copied []ast.PdfIndirectRef, at int, source pageLabels, indices []int) {
	if source.stated && !t.labeled {
		// The pages so far show their page numbers.
		byPage := make(map[int]pageLabel, len(t.pages))
		for _, ref := range t.pages {
			if _, counted := byPage[ref.ObjectNum]; !counted {
				byPage[ref.ObjectNum] = pageLabels{}.at(len(byPage))
			}
		}
		t.label(byPage)
	}
	if t.labeled {
		labels := make([]pageLabel, len(indices))
		for i, index := range indices {
			labels[i] = source.at(index)
		}
		t.labels = slices.Insert(t.labels, at, labels...)
	}
	t.asRead = false
	kids := make(ast.PdfArray, len(copied))
	for i, ref := range copied {
		kids[i] = ref
	}
	t.pages = slices.Insert(t.pages, at, copied...)
	t.kids = slices.Insert(t.kids, at, kids...)
}

// write writes the page labels and, when an inserted page brought its
// structure, the structure tree.
func (t *insertedTree) write(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
	var labels []pageLabel
	if t.labeled {
		labels = heldPageLabels(t.pages, func(i int) pageLabel { return t.labels[i] })
	}
	if err := relabelPages(ctx, alloc, doc, t.catalogRef, labels, t.labeled); err != nil {
		return err
	}
	if !t.carried {
		if t.structs != nil {
			for _, u := range t.structs.untagged {
				stripStructKeys(alloc, u.copier, u.pages)
			}
		}
		return nil
	}
	rootRef, err := t.structs.finish(ctx)
	if err != nil {
		return fmt.Errorf("carrying the inserted pages' structure: %w", err)
	}
	catalog, err := LiveCatalogDict(ctx, alloc, doc, t.catalogRef)
	if err != nil {
		return fmt.Errorf("naming the structure tree in the catalog: %w", err)
	}
	if current, _ := catalog["StructTreeRoot"].(ast.PdfIndirectRef); current != rootRef {
		updated := maps.Clone(catalog)
		updated["StructTreeRoot"] = rootRef
		alloc.AllocAt(t.catalogRef.ObjectNum, updated)
	}
	return nil
}
