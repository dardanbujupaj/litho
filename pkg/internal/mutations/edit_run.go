package mutations

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// EditRun applies the edits queued for one document to one allocator, and
// holds what they share, so that an edit repeated for every page or every
// field loads, copies and writes it once.
//
// The fonts the edits draw with are held open: an edit records the glyphs it
// draws, and [EditRun.Settle] writes each font. Until then the font objects
// the edits name are null. An edit that may read a font has to find it
// written, so Settle runs before it, and once after the last edit.
//
// What the run copied from another document stays in it too, for the edits that
// copy from that document again: the pages stamped with, and the pages
// inserted. So do the images stamped, and what finding a field or the pages
// sharing their content read of the document. The page labels and the structure
// tree the insertions change are written once, by Settle, like the fonts.
//
// A run serves one document and one allocator, on one goroutine, and is
// dropped with them. Applying the same edits again takes a new run.
type EditRun struct {
	fonts fontStore
	// stamped and inserted hold what the edits copied from each document, those
	// StampPDF draws pages of and those InsertPages takes pages from.
	stamped  map[*document.Document]*stampSource
	inserted map[*document.Document]*insertSource
	// images holds the images the edits stamped.
	images map[stampImage]stampImageObject
	// fields is what the edits read of the form to find the fields they set.
	fields fieldIndex
	// contents lists the pages of each /Contents object the stamps found.
	contents pagesOfContents
	// tree is the page tree and the structure tree the insertions hold open,
	// nil when none does.
	tree *insertedTree
}

// NewEditRun returns a run that holds nothing.
func NewEditRun() *EditRun {
	return &EditRun{
		stamped:  make(map[*document.Document]*stampSource),
		inserted: make(map[*document.Document]*insertSource),
		images:   make(map[stampImage]stampImageObject),
	}
}

// Settle writes what the run holds open: the page labels and the structure
// tree the insertions changed, and the fonts drawn with since the last
// Settle, each subset to every glyph the run has drawn, at the numbers the
// edit that drew with it first left for it.
//
// It forgets the copies made of other documents, the images, the trees, and
// what it read of the fields and the pages. An edit that runs after it may
// change any of them in place, and an object it changed is no longer the one a
// later edit asks for.
func (r *EditRun) Settle(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
	if r.tree != nil {
		if err := r.tree.write(ctx, alloc, doc); err != nil {
			return err
		}
		r.tree = nil
	}
	clear(r.stamped)
	clear(r.inserted)
	clear(r.images)
	r.fields.forget()
	r.contents.forget()
	return r.fonts.write(ctx, alloc, doc)
}
