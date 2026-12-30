package mutations

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// rebuildEmbeddedFiles writes the embedded file attachments of every source
// onto dst, or leaves dst untouched when no source carries any.
//
// Attachments hang off the catalog name tree at /Names /EmbeddedFiles (ISO
// 32000-1, 7.7.4) and the catalog /AF array names the ones a PDF/A-3 or
// Factur-X document treats as associated files (ISO 32000-2, 14.13). Split and
// merge build a fresh catalog and copied neither, so every attachment was lost,
// and a Factur-X invoice came out as a file that is no longer a Factur-X
// document.
//
// Merging two documents that attach the same name yields one name tree that
// cannot hold both, since keys in a name tree are unique and sorted (ISO
// 32000-1, 7.9.6). Later duplicates are suffixed rather than dropped: losing an
// attachment is the bug being fixed here, so a renamed copy is the better
// answer, and a merge of a document with itself keeps both payloads.
//
// # Corpus evidence
//
//   - facturx: all 150 fixtures came out of a merge without the
//     ZUGFeRD-invoice.xml that IS the invoice.
func rebuildEmbeddedFiles(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	sources []acroFormSource,
	dst ast.PdfDict,
) error {
	var entries []EFEntry
	var associated ast.PdfArray
	used := make(map[string]int)

	for _, src := range sources {
		names, err := document.ResolveDict(ctx, src.Doc, src.Catalog["Names"])
		if err == nil && names != nil {
			var srcEntries []EFEntry
			// No allocator: it holds the OUTPUT, which numbers its objects
			// independently of the source, so reading through it would answer
			// with an unrelated object that happens to share a number.
			//
			// Losing an attachment is the bug this function exists to fix, so
			// a tree the end of ctx left unread is refused rather than carried
			// across short.
			if CollectEmbeddedFileEntries(ctx, nil, src.Doc, names["EmbeddedFiles"], &srcEntries) {
				return fmt.Errorf("reading a source document's attachments: %w", ctx.Err())
			}
			for _, e := range srcEntries {
				copied, err := src.Copier.CopyObject(ctx, e.Ref)
				if err != nil {
					src.Doc.Logger.Debug("copying embedded file failed",
						slog.String("name", e.Name),
						slog.Any("err", err),
					)
					continue
				}
				entries = append(entries, EFEntry{Name: uniqueEFName(used, e.Name), Ref: copied})
			}
		}

		af, err := document.ResolveArray(ctx, src.Doc, src.Catalog["AF"])
		if err != nil || af == nil {
			continue
		}
		for _, spec := range af {
			copied, err := src.Copier.CopyObject(ctx, spec)
			if err != nil {
				src.Doc.Logger.Debug("copying associated file failed", slog.Any("err", err))
				continue
			}
			associated = append(associated, copied)
		}
	}

	if len(entries) > 0 {
		addNameTree(alloc, dst, "EmbeddedFiles", alloc.Alloc(ast.PdfDict{"Names": EmbeddedFilesArray(entries)}))
	}
	if len(associated) > 0 {
		dst["AF"] = alloc.Alloc(associated)
	}
	return nil
}

// uniqueEFName returns name, or name with a counter appended when an earlier
// source already claimed it, so a name tree keeps one key per attachment.
func uniqueEFName(used map[string]int, name string) string {
	n, taken := used[name]
	if !taken {
		used[name] = 1
		return name
	}
	for {
		n++
		candidate := fmt.Sprintf("%s (%d)", name, n)
		if _, clash := used[candidate]; !clash {
			used[name] = n
			used[candidate] = 1
			return candidate
		}
	}
}
