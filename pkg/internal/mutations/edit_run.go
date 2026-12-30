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
// A run serves one document and one allocator, on one goroutine, and is
// dropped with them. Applying the same edits again takes a new run.
type EditRun struct {
	fonts fontStore
}

// NewEditRun returns a run that holds nothing.
func NewEditRun() *EditRun { return &EditRun{} }

// Settle writes what the run holds open: the fonts drawn with since the last
// Settle, each subset to every glyph the run has drawn, at the numbers the
// edit that drew with it first left for it.
func (r *EditRun) Settle(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) error {
	return r.fonts.write(ctx, alloc, doc)
}
