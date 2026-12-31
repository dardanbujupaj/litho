package document

import (
	"context"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// Bead is a rectangle of a page an article runs through (ISO 32000-1, 12.4.3),
// in default user space, two opposite corners in any order.
type Bead struct {
	Rect [4]float64
}

// PageBeads returns the beads page holds, article after article and each in the
// order its article reads them. The slice is shared: a caller does not change
// it.
//
// The articles are walked by the first call and kept: a file can hold as many
// beads as pages, and each page asks for its own. A call that ctx ends keeps
// nothing. Safe for concurrent use.
func (d *Document) PageBeads(ctx context.Context, page *Page) []Bead {
	beads := d.beads.Load()
	if beads == nil {
		read := d.readBeads(ctx)
		if ctx.Err() != nil {
			return nil
		}
		beads = &read
		d.beads.Store(beads)
	}
	return (*beads)[page.Ref]
}

// readBeads reads the beads of the articles the catalog's /Threads lists, by the
// page each names. What does not read as an article or a bead is passed over.
//
// A bead belongs to one article (12.4.3), so one a damaged file names from a
// second article stays in the first, and ends the second there: every article
// of a file could otherwise read the same beads again.
func (d *Document) readBeads(ctx context.Context) map[ast.PdfIndirectRef][]Bead {
	beads := make(map[ast.PdfIndirectRef][]Bead)
	// Resolved through ResolveCatalog so a damaged /Root that names a
	// non-catalog still finds the articles, matching the reader's recovery.
	catalog, err := ResolveCatalog(ctx, d)
	if err != nil {
		d.Logger.Debug("articles: resolving the catalog", slog.Any("err", err))
		return beads
	}
	articles, err := ResolveArray(ctx, d, catalog.Dict["Threads"])
	if err != nil {
		d.Logger.Debug("articles: resolving /Threads", slog.Any("err", err))
		return beads
	}
	visited := make(map[int]bool)
	for _, obj := range articles {
		article, err := ResolveDict(ctx, d, obj)
		if err != nil || article == nil {
			continue
		}
		next, isRef := article["F"].(ast.PdfIndirectRef)
		for isRef && ctx.Err() == nil && !VisitedBefore(next, visited) {
			dict, err := ResolveDict(ctx, d, next)
			if err != nil || dict == nil {
				break
			}
			page, _ := dict["P"].(ast.PdfIndirectRef)
			var bead Bead
			if rect, err := ResolveArray(ctx, d, dict["R"]); err == nil && len(rect) == len(bead.Rect) {
				for i := range rect {
					bead.Rect[i] = Float(rect[i])
				}
			}
			beads[page] = append(beads[page], bead)
			next, isRef = dict["N"].(ast.PdfIndirectRef)
		}
	}
	return beads
}
