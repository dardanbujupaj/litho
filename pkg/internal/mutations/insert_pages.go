package mutations

import (
	"context"
	"fmt"
	"maps"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// InsertPages copies pages from a source document into the target document at
// the given 0-based position. Position 0 inserts before the first page;
// position equal to the current page count appends. If sourcePageNums is
// empty, all source pages are inserted. Page numbers in sourcePageNums are
// 1-based, and one named more than once is inserted each time, a page of its
// own (see [pageRanks] and [shareRepeatedPages]).
//
// It treats the copied pages as [Merge] treats a later source's: their fields
// join the form under their own names, their signed signature fields are drawn
// into the pages and stay out of the form (see [bakeSignedSignatures] and
// [mergeInsertedFields]), and the target's catalog /Version is raised to the
// version the source reads as (see [raiseMergedCatalogVersion]). The rewrite
// raises the header (see [FullRewriteConfig.PageSources]). Every page keeps
// the label it displayed (see [insertedTree.insert]), and the inserted optional
// content stays drawn or hidden as its source configured it (see
// [insertOptionalContent]).
//
// The insertions of a run write what the pages of one source share once: a
// later one names the fonts, images, forms and other objects an earlier one
// copied, where the source holds one object, and copies anew what one page owns
// (see [shareRepeatedPages]).
func (r *EditRun) InsertPages(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	doc *document.Document,
	targetPages []*document.Page,
	pos int,
	srcDoc *document.Document,
	srcPages []*document.Page,
	sourcePageNums []int,
) error {
	if pos < 0 || pos > len(targetPages) {
		return fmt.Errorf("inserting at position %d: %w (positions run 0 to %d)", pos, ErrInvalidPageNumber, len(targetPages))
	}

	// The insertion may bring fields into the form, and rewrites pages.
	r.fields.forget()
	r.contents.forget()

	// Determine which source pages to insert, and where each stands in the
	// source.
	pagesToInsert := srcPages
	srcIndices := make([]int, len(srcPages))
	for i := range srcIndices {
		srcIndices[i] = i
	}
	if len(sourcePageNums) > 0 {
		pagesToInsert = make([]*document.Page, len(sourcePageNums))
		srcIndices = make([]int, len(sourcePageNums))
		for i, num := range sourcePageNums {
			if num < 1 || num > len(srcPages) {
				return fmt.Errorf("inserting source page %d: %w (source has %d pages)", num, ErrInvalidPageNumber, len(srcPages))
			}
			pagesToInsert[i] = srcPages[num-1]
			srcIndices[i] = num - 1
		}
	}

	if len(pagesToInsert) == 0 {
		return nil
	}

	// Resolve the catalog and pages tree.
	catalogRef, ok := CatalogRef(ctx, doc)
	if !ok {
		return fmt.Errorf("trailer missing /Root indirect reference")
	}

	catalogDict := ResolveFromAllocOrDoc(ctx, alloc, doc, catalogRef)
	if catalogDict == nil {
		return fmt.Errorf("resolving catalog dict")
	}
	first := r.tree == nil
	tree, err := r.insertedTree(ctx, alloc, doc, catalogRef, targetPages)
	if err != nil {
		return err
	}
	if !first && tree.structs != nil {
		tree.structs.resume(ctx, doc)
	}
	src := r.insertSource(doc, srcDoc, srcPages)

	// The inserted pages carry their structure into the target's tree, or into
	// a tree of their own when the target has none (see [structOutput]). A
	// target whose tree cannot be extended whole keeps it as it is, and the
	// pages join it untagged.
	marking := bakeUnmarked
	switch {
	case tree.extendable && hasStructTree(ctx, srcDoc):
		marking = bakeTagged
	case tree.tagged, compliance.ClaimsAccessibility(ctx, doc, catalogDict):
		// No structure element of the target encloses a copied widget (see
		// [untaggedTags] for a target with no structure tree).
		marking = bakeArtifacts
	}

	current, at := tree.pages, tree.place(targetPages, pos)

	// Copy source page objects into the target allocator. copyPageForOutput
	// carries the Resources, MediaBox, CropBox and Rotate the source pages
	// inherited from their own tree, since the flat target tree gives them
	// nothing to inherit. A source page named more than once is copied once
	// for each naming, each later round by a copier of its own (see
	// [pageRanks] and [shareRepeatedPages]), with elements of its own in the
	// structure tree.
	kept := pageObjectNums(pagesToInsert)
	copiedRefs := make([]ast.PdfIndirectRef, len(pagesToInsert))
	firstCopies := make(map[int]ast.PdfIndirectRef)
	var copier *writer.Copier
	var untagged []untaggedCopy
	newTree := false
	for rank, indices := range pageRanks(pagesToInsert) {
		rankPages := pagesAt(pagesToInsert, indices)
		overrides, late, structs, err := src.copyPlan(ctx, rankPages, kept, marking)
		if err != nil {
			return err
		}
		c := writer.NewCopier(srcDoc, alloc).WithLateOverrides(late)
		if len(overrides) > 0 {
			c.WithOverrides(overrides)
		}
		if !src.copies.empty() {
			if err := shareRepeatedPages(ctx, src.copies, c, rankPages, firstCopies); err != nil {
				return err
			}
		}
		if rank == 0 {
			copier = c
		}
		if structs != nil {
			if tree.structs == nil {
				_, lang := catalogLang(ctx, alloc, doc, catalogDict)
				tree.structs, tree.tagged, newTree = newStructOutput(alloc, lang), true, true
			}
			tree.structs.expect(structs, c)
		}

		copied := make([]ast.PdfIndirectRef, 0, len(indices))
		for _, i := range indices {
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("inserting pages canceled: %w", err)
			}
			ref, err := copyPageForOutput(ctx, c, alloc, srcDoc, pagesToInsert[i], src.media)
			if err != nil {
				return fmt.Errorf("copying source page %d: %w", i+1, err)
			}
			copiedRefs[i] = ref
			copied = append(copied, ref)
			if rank == 0 && pagesToInsert[i].Ref.ObjectNum > 0 {
				firstCopies[pagesToInsert[i].Ref.ObjectNum] = ref
			}
		}
		if rank == 0 {
			// A later round follows the references to the pages of this call to
			// their first copies, so only the first round's copies are shared.
			src.copies.record(c)
		}
		if structs == nil {
			untagged = append(untagged, untaggedCopy{copier: c, pages: copied})
			continue
		}
		// In a tree of their own the pages' elements are the whole tree. In
		// the target's they join where their pages did, a later round's after
		// the elements an earlier one put there.
		place := -1
		if !newTree {
			place = tree.structs.insertionIndex(ctx, structs, current, at)
		}
		if err := tree.structs.add(ctx, structs, copied, place); err != nil {
			return fmt.Errorf("carrying the inserted pages' structure: %w", err)
		}
		tree.carried = true
	}

	if first {
		// Update /Parent on the pages the document held to point to the pages
		// node, which the insertions of a run leave as they find it.
		if err := adoptPages(ctx, alloc, doc, tree, targetPages); err != nil {
			return err
		}
	}
	for _, ref := range copiedRefs {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("inserting pages canceled: %w", err)
		}
		if obj, ok := alloc.Pending()[ref.ObjectNum]; ok {
			if pageDict, ok := obj.(ast.PdfDict); ok {
				pageDict["Parent"] = tree.pagesRef
			}
		}
	}

	if err := mergeInsertedFields(ctx, alloc, doc, catalogRef, current, srcDoc, copier, copiedRefs); err != nil {
		return fmt.Errorf("adding the inserted pages' form fields: %w", err)
	}
	labels, err := src.document.pageLabels(ctx)
	if err != nil {
		return err
	}

	// Replace the /Pages dict with a flat tree: pages [0..at) + inserted +
	// pages [at..).
	tree.insert(copiedRefs, at, labels, srcIndices)
	alloc.AllocAt(tree.pagesRef.ObjectNum, ast.PdfDict{
		"Type":  ast.PdfName("Pages"),
		"Kids":  tree.kids,
		"Count": ast.PdfInt(len(tree.kids)),
	})

	if err := insertOptionalContent(ctx, alloc, doc, catalogRef, srcDoc, copier); err != nil {
		return fmt.Errorf("adding the inserted pages' optional content: %w", err)
	}

	// The inserted pages need the version their source reads as, as a merge's
	// pages do. The header is the rewrite's to raise (see
	// [FullRewriteConfig.PageSources]).
	if catalog := ResolveFromAllocOrDoc(ctx, alloc, doc, catalogRef); catalog != nil {
		raised := maps.Clone(catalog)
		if raiseMergedCatalogVersion(raised, srcDoc.Version) {
			alloc.AllocAt(catalogRef.ObjectNum, raised)
		}
	}

	for _, u := range untagged {
		switch {
		case tree.structs != nil:
			// The tree drops the keys last, after every copy from the source,
			// whose content may name structure keys the tree has to carry or,
			// from a round copied without its structure, drop.
			tree.structs.untag(u.copier, u.pages)
		case tree.tagged:
			// The inserted content joins a tagged document without its
			// structure, so its keys index none of the target's /ParentTree
			// entries.
			stripStructKeys(alloc, u.copier, u.pages)
		}
	}
	return nil
}

// adoptPages has each page tree lists that the document held name the pages
// node as its /Parent, with the attributes it inherited from the nodes the flat
// tree drops. A page an earlier insertion staged already names it.
func adoptPages(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, tree *insertedTree, targetPages []*document.Page) error {
	readerPages := make(map[int]*document.Page, len(targetPages))
	for _, page := range targetPages {
		readerPages[page.Ref.ObjectNum] = page
	}
	for _, ref := range tree.pages {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("inserting pages canceled: %w", err)
		}
		page, ok := readerPages[ref.ObjectNum]
		if !ok {
			continue
		}
		base := latestPageDict(alloc, page)
		newDict := make(ast.PdfDict, len(base)+4)
		maps.Copy(newDict, base)
		newDict["Parent"] = tree.pagesRef
		materializeInheritedAttrs(ctx, alloc, doc, newDict, page)
		alloc.AllocAt(page.Ref.ObjectNum, newDict)
	}
	return nil
}

// hasStructTree reports whether doc's catalog names a structure tree root
// (ISO 32000-1, 14.7.2).
func hasStructTree(ctx context.Context, doc *document.Document) bool {
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil || catalog == nil {
		return false
	}
	root, err := document.ResolveDict(ctx, doc, catalog.Dict["StructTreeRoot"])
	return err == nil && root != nil
}
