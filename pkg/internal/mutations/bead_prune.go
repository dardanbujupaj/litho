package mutations

import (
	"context"
	"maps"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// pruneArticleBeads unlinks the article beads that sit on pages the operation
// removed, keeping each thread a valid ring.
//
// A bead names its page in /P and chains to its neighbours through /N and /V
// (ISO 32000-1, 12.4.3), and the thread names its first bead in /F. A bead left
// in the ring therefore keeps its page in the output.
//
// Splicing rather than dropping: unlike split, delete keeps the catalog, so
// /Threads still lists the articles and they are meant to keep working. A thread
// that loses every bead goes, since an article with no beads has nothing to say.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100184.pdf: a bead left in the ring held on to 3649
//     bytes of the page the deletion had just removed.
func pruneArticleBeads(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	doc *document.Document,
	catalogDict ast.PdfDict,
	removed map[int]bool,
) {
	threadsObj, hasThreads := catalogDict["Threads"]
	if !hasThreads {
		return
	}
	threads, err := document.ResolveArray(ctx, doc, threadsObj)
	if err != nil {
		return
	}

	rings := &beadRings{ringOf: make(map[int]*beadRing)}
	keptThreads := make(ast.PdfArray, 0, len(threads))
	changed := false
	for _, threadObj := range threads {
		if rings.splice(ctx, alloc, doc, threadObj, removed) {
			changed = true
			continue
		}
		keptThreads = append(keptThreads, threadObj)
	}
	if !changed {
		return
	}
	if ref, isRef := threadsObj.(ast.PdfIndirectRef); isRef {
		alloc.AllocAt(ref.ObjectNum, keptThreads)
		return
	}
	catalogRef, ok := CatalogRef(ctx, doc)
	if !ok {
		return
	}
	// pruneCatalogDestinations may already have queued a catalog. Building this
	// one from the original would silently undo the destinations it dropped.
	base := catalogDict
	if pending, queued := alloc.Pending()[catalogRef.ObjectNum].(ast.PdfDict); queued {
		base = pending
	}
	newCatalog := make(ast.PdfDict, len(base))
	maps.Copy(newCatalog, base)
	newCatalog["Threads"] = keptThreads
	alloc.AllocAt(catalogRef.ObjectNum, newCatalog)
}

// beadRing is the ring of the beads of one article: the first of them that
// stays, zero when none does, and the beads that go.
type beadRing struct {
	first ast.PdfIndirectRef
	gone  map[int]bool
}

// beadRings holds the rings [pruneArticleBeads] spliced, by the object number of
// each bead. A bead belongs to one article (ISO 32000-1, 12.4.3), so one a
// damaged file names from a second article stays in the ring that held it
// first: every thread of a file could otherwise read the same beads again.
type beadRings struct {
	ringOf map[int]*beadRing
}

// splice rebuilds one thread's ring from the beads whose pages survived,
// reporting whether the thread itself must be dropped.
func (r *beadRings) splice(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	doc *document.Document,
	threadObj ast.PdfObject,
	removed map[int]bool,
) bool {
	thread, err := document.ResolveDict(ctx, doc, threadObj)
	if err != nil || thread == nil {
		return false
	}

	beads, joined := r.read(ctx, doc, thread["F"])
	ring := &beadRing{gone: make(map[int]bool)}
	survivors := make([]ast.PdfIndirectRef, 0, len(beads))
	for _, bead := range beads {
		r.ringOf[bead.ObjectNum] = ring
		dict, resolveErr := document.ResolveDict(ctx, doc, bead)
		if resolveErr != nil || dict == nil {
			ring.gone[bead.ObjectNum] = true
			continue
		}
		if pageRef, isRef := dict["P"].(ast.PdfIndirectRef); isRef && removed[pageRef.ObjectNum] {
			ring.gone[bead.ObjectNum] = true
			continue
		}
		survivors = append(survivors, bead)
	}
	first, isRef := thread["F"].(ast.PdfIndirectRef)
	switch {
	case len(survivors) > 0:
		ring.first = survivors[0]
	case joined != nil:
		// Its beads all belong to a ring read before, or went.
		ring.first = joined.first
		if isRef && r.ringOf[first.ObjectNum] == joined && !joined.gone[first.ObjectNum] {
			return false
		}
	}
	// A bead that leads into another ring can lead to one that left it.
	if len(ring.gone) == 0 && (joined == nil || len(joined.gone) == 0) {
		return false
	}
	if ring.first.ObjectNum == 0 {
		return true
	}

	for i, bead := range survivors {
		dict, resolveErr := document.ResolveDict(ctx, doc, bead)
		if resolveErr != nil || dict == nil {
			continue
		}
		newBead := make(ast.PdfDict, len(dict))
		maps.Copy(newBead, dict)
		newBead["N"] = survivors[(i+1)%len(survivors)]
		newBead["V"] = survivors[(i-1+len(survivors))%len(survivors)]
		alloc.AllocAt(bead.ObjectNum, newBead)
	}

	if ref, isRef := threadObj.(ast.PdfIndirectRef); isRef {
		newThread := make(ast.PdfDict, len(thread))
		maps.Copy(newThread, thread)
		newThread["F"] = ring.first
		alloc.AllocAt(ref.ObjectNum, newThread)
	}
	return false
}

// read walks a thread's beads from its first one, following /N until it comes
// back round or leads into a ring read before, which joined is then.
func (r *beadRings) read(ctx context.Context, doc *document.Document, first ast.PdfObject) (beads []ast.PdfIndirectRef, joined *beadRing) {
	visited := make(map[int]bool)
	current := first
	for ctx.Err() == nil {
		ref, isRef := current.(ast.PdfIndirectRef)
		if !isRef || visited[ref.ObjectNum] {
			break
		}
		if ring := r.ringOf[ref.ObjectNum]; ring != nil {
			return beads, ring
		}
		visited[ref.ObjectNum] = true
		beads = append(beads, ref)

		dict, err := document.ResolveDict(ctx, doc, current)
		if err != nil || dict == nil {
			break
		}
		current = dict["N"]
	}
	return beads, nil
}
