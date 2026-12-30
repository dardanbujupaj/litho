package mutations

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// applyAlone applies one edit in a run of its own and settles it, as a
// document edited once is.
func applyAlone(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, edit func(*EditRun) error) error {
	run := NewEditRun()
	if err := edit(run); err != nil {
		return err
	}
	return run.Settle(ctx, alloc, doc)
}

// StampText is [EditRun.StampText] alone in its run.
func StampText(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, pages []*document.Page, opts TextStampOptions, pageNums []int) error {
	return applyAlone(ctx, alloc, doc, func(r *EditRun) error { return r.StampText(ctx, alloc, doc, pages, opts, pageNums) })
}

// SetFormField is [EditRun.SetFormField] alone in its run.
func SetFormField(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, name, value string, opts FieldOptions) error {
	return applyAlone(ctx, alloc, doc, func(r *EditRun) error { return r.SetFormField(ctx, alloc, doc, name, value, opts) })
}

// SetFormFieldValues is [EditRun.SetFormFieldValues] alone in its run.
func SetFormFieldValues(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, name string, values []string, opts FieldOptions) error {
	return applyAlone(ctx, alloc, doc, func(r *EditRun) error {
		return r.SetFormFieldValues(ctx, alloc, doc, name, values, opts)
	})
}

// InsertPages is [EditRun.InsertPages] alone in its run.
func InsertPages(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, targetPages []*document.Page, pos int, srcDoc *document.Document, srcPages []*document.Page, sourcePageNums []int) error {
	return applyAlone(ctx, alloc, doc, func(r *EditRun) error {
		return r.InsertPages(ctx, alloc, doc, targetPages, pos, srcDoc, srcPages, sourcePageNums)
	})
}

// StampImage is [EditRun.StampImage] alone in its run.
func StampImage(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, pages []*document.Page, opts ImageStampOptions, pageNums []int) error {
	return applyAlone(ctx, alloc, doc, func(r *EditRun) error { return r.StampImage(ctx, alloc, doc, pages, opts, pageNums) })
}
