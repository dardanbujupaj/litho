package mutations

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

// structPrune decides which elements of a structure tree outlive the pages an
// operation takes out of the document, and rewrites the ones that stay so they
// name none of those pages.
//
// A structure element names the page its content sits on in /Pg (ISO 32000-1,
// 14.7.2, Table 323), so an element left behind both describes a page the
// document no longer has and, because a rewrite copies whatever it reaches,
// keeps that page and its content stream in the output.
//
// Objects are read from alloc first, so a prune composes with the edits earlier
// stages queued there, and every rewrite is queued in alloc at the object's own
// number. DeletePages prunes the document in place; a copy of some pages into
// another document prunes a scratch allocator in the source's numbering, whose
// objects then stand in for the source's when the copy runs (see
// [newStructSource]).
type structPrune struct {
	alloc *writer.ObjAllocator
	doc   *document.Document
	// gone reports whether the page an entry names leaves the document.
	gone func(ast.PdfIndirectRef) bool
	// keptAnnots holds the annotations the pages that stay list in /Annots. An
	// object reference to an annotation outside it dies (see
	// [structPrune.objectOnGonePage]).
	keptAnnots map[int]bool
	// dropEmptied drops an element that carries no content that stays once
	// the operation took something from it, whatever page it names (see
	// [structPrune.element]): it describes nothing the output holds. An
	// element naming no page whose kids all went otherwise stays behind empty,
	// as a Form element left with no widget, which ISO 14289-1, 7.18.4
	// forbids.
	dropEmptied bool
	// keepAlways holds the elements kept whatever pages go, as the Document
	// element at the top of a copied tree is (see [newStructSource]).
	keepAlways map[int]bool
	// index holds the tree already read, nil when it is not, and pages the
	// object numbers of the pages that stay, which it is asked for. What it
	// says goes is not walked (see [structIndex]).
	index *structIndex
	pages map[int]bool
	memo  map[int]structElemVerdict
	// arrays remembers what pruning each /K array written as an object of
	// its own produced, as memo remembers an element's verdict: the direct
	// elements such an array holds can each name it again as their /K (see
	// [structPrune.kids]).
	arrays map[int]structKidsResult
	// values remembers what pruning each /ParentTree array written as an
	// object of its own produced ([structPrune.parentTreeValue]), and refsLeft
	// whether each such /Ref array kept an entry ([structPrune.refs]): thousands
	// of keys, or of elements, can name one array of thousands.
	values   map[int]prunedValue
	refsLeft map[int]bool
	// truncated reports that a walk stopped at [document.MaxTreeDepth] with part
	// of the tree unread.
	truncated bool
	// reached lists the elements memo decides on in the order the walks came to
	// them, and settled how many of them [structPrune.settle] is done with.
	reached []int
	settled int
	// climbed holds the elements [structPrune.clearGonePgOnAncestors] climbed
	// from or through.
	climbed map[int]bool
}

// structElemVerdict is what pruning one element decided, remembered so an
// element named more than once is pruned once and answers the same every time:
// whether it goes, and whether it carries content that stays (see
// [structPrune.element]).
type structElemVerdict struct{ drop, carries bool }

// prunedValue is what stands for a /ParentTree value once pruned, nil when the
// entry goes, and whether the prune changed it.
type prunedValue struct {
	value   ast.PdfObject
	changed bool
}

// newStructPrune returns a prune of the tree doc holds as alloc stages it, for
// an operation after which the pages gone reports no longer belong to the
// document. keptAnnots lists the annotations the remaining pages list.
func newStructPrune(alloc *writer.ObjAllocator, doc *document.Document, gone func(ast.PdfIndirectRef) bool, keptAnnots map[int]bool, dropEmptied bool) *structPrune {
	return &structPrune{
		alloc:       alloc,
		doc:         doc,
		gone:        gone,
		keptAnnots:  keptAnnots,
		dropEmptied: dropEmptied,
		memo:        make(map[int]structElemVerdict),
		arrays:      make(map[int]structKidsResult),
		values:      make(map[int]prunedValue),
		refsLeft:    make(map[int]bool),
		climbed:     make(map[int]bool),
	}
}

// pageAnnotations returns the object numbers of the annotations the pages
// list in /Annots, read from alloc first.
func pageAnnotations(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document, pages []ast.PdfIndirectRef) map[int]bool {
	out := make(map[int]bool)
	for _, page := range pages {
		dict, err := resolveDictAllocFirst(ctx, alloc, doc, page)
		if err != nil || dict == nil {
			continue
		}
		annots, err := resolveArrayAllocFirst(ctx, alloc, doc, dict["Annots"])
		if err != nil {
			continue
		}
		for _, annot := range annots {
			if ref, isRef := annot.(ast.PdfIndirectRef); isRef {
				out[ref.ObjectNum] = true
			}
		}
	}
	return out
}

// pruneStructTree drops the structure elements that describe pages a deletion
// removed: an element on a removed page none of whose descendants survives,
// and an element every kid of which went, which describes nothing the
// document holds any more. The root's single Document element stays whatever
// its kids (see [rootDocument]).
//
// Every entry of the tree that names elements is pruned with the /K hierarchy:
// the /ParentTree, the /IDTree and each element's /Ref (ISO 32000-2, Table
// 355). Each is a live reference the rewrite follows, so an element one of them
// kept would carry its page into the output.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_400_400912.pdf: deleting page 1 carried the page along
//     with 17204 bytes of its content, held there by the structure tree alone
//     once /OpenAction and the form field tree had let go.
//   - govdocs/pdf thread_000_000761.pdf: storing the returned reference again after
//     its /K array was rewritten in place wrote the reference as the array
//     object, which cost the file its whole structure tree.
func pruneStructTree(
	ctx context.Context,
	alloc *writer.ObjAllocator,
	doc *document.Document,
	catalogRef ast.PdfIndirectRef,
	kept []ast.PdfIndirectRef,
	removed map[int]bool,
) error {
	catalogDict, err := LiveCatalogDict(ctx, alloc, doc, catalogRef)
	if err != nil {
		return fmt.Errorf("reading the catalog: %w", err)
	}
	root, err := resolveDictAllocFirst(ctx, alloc, doc, catalogDict["StructTreeRoot"])
	if err != nil || root == nil {
		return nil //nolint:nilerr // An unresolvable /StructTreeRoot is null (ISO 32000-1, 7.3.10): no structure tree to prune.
	}

	p := newStructPrune(alloc, doc, func(ref ast.PdfIndirectRef) bool { return removed[ref.ObjectNum] },
		pageAnnotations(ctx, alloc, doc, kept), true)
	if docElem := rootDocument(ctx, alloc, doc, root); docElem.ObjectNum != 0 {
		p.keepAlways = map[int]bool{docElem.ObjectNum: true}
	}

	newRoot := maps.Clone(root)
	changed := false

	kids := p.kids(ctx, 0, root["K"], false, 0)
	if kids.Changed {
		changed = true
		// A queued /K array was already rewritten in place; storing the returned
		// reference again would write the reference AS the array object and
		// lose the whole structure tree.
		if !kids.Queued {
			setOrDelete(newRoot, "K", kids.Value)
		}
	}
	tree, treeChanged, treeTruncated := p.parentTree(ctx, root["ParentTree"])
	if treeChanged {
		changed = true
		setOrDelete(newRoot, "ParentTree", tree)
	}
	ids, idsChanged, idsTruncated := p.idTree(ctx, root["IDTree"])
	if idsChanged {
		changed = true
		setOrDelete(newRoot, "IDTree", ids)
	}
	p.settle(ctx, p.refs)
	p.emptyDropped(ctx)

	// Any walk stopping short leaves elements naming a removed page, and the
	// rewrite copies whatever the catalog reaches, so the page and its content
	// would ship inside a document reporting one fewer page. Refuse: the error
	// reaches the writer before anything is written, so the caller gets no file
	// rather than a half-pruned one. Pruning /K alone is not enough either,
	// which is why /ParentTree and /IDTree count here too.
	if p.truncated || treeTruncated || idsTruncated {
		return ErrPagePruneIncomplete
	}

	if !changed {
		return nil
	}
	if ref, isRef := catalogDict["StructTreeRoot"].(ast.PdfIndirectRef); isRef {
		alloc.AllocAt(ref.ObjectNum, newRoot)
		return nil
	}
	// A root written directly into the catalog has no number of its own, so
	// the catalog carries the pruned one.
	updated := maps.Clone(catalogDict)
	updated["StructTreeRoot"] = newRoot
	alloc.AllocAt(catalogRef.ObjectNum, updated)
	return nil
}

// emptyDropped rewrites each element the prune dropped without the entries
// that reach content: its /K, /Pg and /Ref. The tree no longer names it, but a
// kept element can still, as its /P where the /ParentTree lists an element its
// parent never lists back in /K, and a rewrite following that /P would follow
// the dropped element's kids to the pages they named.
func (p *structPrune) emptyDropped(ctx context.Context) {
	for _, num := range slices.Sorted(maps.Keys(p.memo)) {
		if !p.memo[num].drop {
			continue
		}
		elem, err := resolveDictAllocFirst(ctx, p.alloc, p.doc, ast.PdfIndirectRef{ObjectNum: num})
		if err != nil || elem == nil {
			continue
		}
		emptied := maps.Clone(elem)
		for _, key := range []ast.PdfName{"K", "Pg", "Ref"} {
			delete(emptied, key)
		}
		if len(emptied) != len(elem) {
			p.alloc.AllocAt(num, emptied)
		}
	}
}

// setOrDelete stores value under key, or removes key when value is nil.
func setOrDelete(dict ast.PdfDict, key ast.PdfName, value ast.PdfObject) {
	if value == nil {
		delete(dict, key)
		return
	}
	dict[key] = value
}

// pageGone reports whether a dictionary's /Pg names a page that goes.
// Structure elements, marked-content references and object references all
// carry it (ISO 32000-1, Tables 323, 324 and 325).
func (p *structPrune) pageGone(dict ast.PdfDict) bool {
	ref, isRef := dict["Pg"].(ast.PdfIndirectRef)
	return isRef && p.gone(ref)
}

// structKidsResult reports what pruning one /K entry produced.
//
// Queued distinguishes the case where the /K array is itself an indirect object
// that was rewritten in place, so the owning element keeps its reference
// untouched, from the case where the owner must store Value. Conflating the two
// left a dropped single kid still referenced by its parent, and with it the page
// it named.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_000_000761.pdf: kept 2196 bytes of the deleted page
//     through a dropped single kid its parent still referenced.
type structKidsResult struct {
	Value     ast.PdfObject
	Changed   bool
	Survivors int
	// Dropped counts the kids that went, and Carries says a kid that stayed
	// carries content that stays (see [structPrune.element]).
	Dropped int
	Carries bool
	Queued  bool
	// Truncated reports that the walk stopped at [document.MaxTreeDepth] with
	// subtree left unread. Everything below that point keeps whatever /Pg it
	// named, so a page the caller asked to delete survives in the output along
	// with its content stream. The caller must refuse rather than report a
	// deletion it did not perform.
	Truncated bool
}

// kids filters the /K entry of owner, the object number of an element or of the
// tree root, 0 for one that has none. ISO 32000-1, Table 323 allows the entry
// to be a single kid or an array of them.
//
// ownerGone says the owning element's /Pg is going, which is what makes a bare
// integer kid, a marked-content identifier on that very page, dead too.
//
// The verdicts are a cache, not a visited set, and the difference matters here.
// This walk fans out over /K, so an element whose /K names the same child twice
// doubles the work at each level. Simply refusing the second visit would answer
// "keep, unchanged" where the first visit may have said "drop", and the two
// entries of one /K array would then disagree. Returning the remembered verdict
// keeps the output exactly what the unguarded walk produced while the work
// stays linear. A /K array written as an object of its own is remembered the
// same way ([structPrune.arrays]): its direct elements, which no element memo
// holds, can each name it again. A well-formed tree never hits either memo,
// because no element or array is named twice.
func (p *structPrune) kids(ctx context.Context, owner int, kidsObj ast.PdfObject, ownerGone bool, depth int) structKidsResult {
	// The two conditions are not the same thing and must not share a branch. An
	// element with no /K is a leaf, which every tagged tree is full of; the depth
	// bound is a subtree this walk never read. Marking the leaf truncated would
	// make the delete refuse on ordinary documents.
	if depth > document.MaxTreeDepth {
		p.truncated = true
		return structKidsResult{Value: kidsObj, Survivors: 1, Carries: true, Truncated: true}
	}
	if kidsObj == nil {
		return structKidsResult{Value: kidsObj, Survivors: 1}
	}

	arr, passed, err := p.kidArray(ctx, owner, kidsObj)
	if err != nil {
		out := p.kid(ctx, kidsObj, ownerGone, depth)
		if out.drop {
			return structKidsResult{Changed: true, Dropped: 1}
		}
		return structKidsResult{Value: out.replacement, Changed: out.replaced, Survivors: 1, Carries: out.carries}
	}

	// An array written as an object of its own answers with what its first
	// walk produced, as an element does: direct elements that each name it
	// again would otherwise fan out 2^depth. Recorded before the descent, so
	// an array reached again below its own walk answers "keep, unchanged".
	arrayRef, arrayIsRef := kidsObj.(ast.PdfIndirectRef)
	if arrayIsRef {
		if prior, done := p.arrays[arrayRef.ObjectNum]; done {
			return prior
		}
		p.arrays[arrayRef.ObjectNum] = structKidsResult{Value: kidsObj, Survivors: 1, Carries: true}
	}

	res := structKidsResult{Changed: passed > 0, Dropped: passed}
	kept := make(ast.PdfArray, 0, len(arr))
	for _, kid := range arr {
		out := p.kid(ctx, kid, ownerGone, depth)
		if out.drop {
			res.Changed = true
			res.Dropped++
			continue
		}
		res.Changed = res.Changed || out.replaced
		res.Carries = res.Carries || out.carries
		kept = append(kept, out.replacement)
	}
	res.Survivors = len(kept)
	switch {
	case !res.Changed:
		res.Value = kidsObj
	case arrayIsRef:
		p.alloc.AllocAt(arrayRef.ObjectNum, kept)
		res.Value, res.Queued = kidsObj, true
	default:
		res.Value = kept
	}
	if arrayIsRef {
		p.arrays[arrayRef.ObjectNum] = res
	}
	return res
}

// kidArray returns the kids of owner's /K array the prune looks at, and how
// many it passes over because the index says they go. It returns an error when
// kidsObj is no array.
func (p *structPrune) kidArray(ctx context.Context, owner int, kidsObj ast.PdfObject) (ast.PdfArray, int, error) {
	if list, long := p.index.list(owner, kidsObj); long {
		positions := list.index.positions(p.pages)
		arr := make(ast.PdfArray, len(positions))
		for i, at := range positions {
			arr[i] = list.kids[at]
		}
		return arr, len(list.kids) - len(arr), nil
	}
	if ref, isRef := kidsObj.(ast.PdfIndirectRef); isRef && p.index != nil && p.index.nodes[ref.ObjectNum] != nil {
		return nil, 0, errLoneKid
	}
	arr, err := resolveArrayAllocFirst(ctx, p.alloc, p.doc, kidsObj)
	return arr, 0, err
}

// errLoneKid is what [structPrune.kidArray] returns for an entry that names an
// element rather than an array of them.
var errLoneKid = errors.New("the /K entry is a lone kid")

// indexed returns the verdict on element num when the index gives it without a
// walk: that it goes. The verdict is remembered as one a walk reached is.
func (p *structPrune) indexed(num int) bool {
	if p.index == nil {
		return false
	}
	if _, done := p.memo[num]; done || !p.index.goes(num, p.pages) {
		return false
	}
	p.memo[num] = structElemVerdict{drop: true}
	return true
}

// elementDict returns the dictionary of the element, or the other kid, at obj.
func (p *structPrune) elementDict(ctx context.Context, obj ast.PdfObject) (ast.PdfDict, error) {
	if ref, isRef := obj.(ast.PdfIndirectRef); isRef && p.index != nil {
		if _, staged := p.alloc.Pending()[ref.ObjectNum]; !staged {
			if dict, held := p.index.dicts[ref.ObjectNum]; held {
				return dict, nil
			}
		}
	}
	return resolveDictAllocFirst(ctx, p.alloc, p.doc, obj)
}

// kidOutcome is what pruning one kid of a structure element decided.
type kidOutcome struct {
	drop bool
	// replacement takes the kid's place in its owner's /K, and replaced says
	// it differs from the kid: only a kid written directly into /K is
	// replaced, an indirect element being rewritten at its own number.
	replacement ast.PdfObject
	replaced    bool
	// carries says the kid describes content on a page that stays (see
	// [structPrune.element]).
	carries bool
}

// kid decides the fate of one kid of a structure element: whether it must be
// dropped, and otherwise what takes its place in the owner's /K and whether
// that differs from the kid. Only a kid written directly into /K is replaced:
// an indirect element is rewritten at its own number.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_100_100587.pdf: reading only an /OBJR's own /Pg kept one
//     naming a link annotation on the deleted page, and through the link's
//     /GoTo the page itself.
func (p *structPrune) kid(ctx context.Context, kid ast.PdfObject, ownerGone bool, depth int) kidOutcome {
	// A bare integer is a marked-content identifier in the owner's own page
	// content (ISO 32000-1, 14.7.4.2). It survives exactly as long as that page.
	if _, isInt := kid.(ast.PdfInt); isInt {
		return kidOutcome{drop: ownerGone, replacement: kid, carries: !ownerGone}
	}
	if ref, isRef := kid.(ast.PdfIndirectRef); isRef && p.indexed(ref.ObjectNum) {
		return kidOutcome{drop: true, replacement: kid}
	}
	dict, err := p.elementDict(ctx, kid)
	if err != nil || dict == nil {
		return kidOutcome{replacement: kid}
	}
	// A marked-content or object reference has no descendants to save. Its /Pg is
	// optional (ISO 32000-1, Tables 324 and 325) and defaults to the owning
	// element's page, so one without it dies with that page exactly as a bare
	// marked-content identifier does. Reading only its own /Pg would keep an
	// /OBJR naming a link annotation on the deleted page, and through the
	// link's /GoTo the page itself.
	if kind, _ := dict["Type"].(ast.PdfName); kind == "MCR" || kind == "OBJR" {
		gone := ownerGone
		if _, hasOwnPage := dict["Pg"]; hasOwnPage {
			gone = p.pageGone(dict)
		}
		if !gone && kind == "OBJR" {
			gone = p.objectOnGonePage(ctx, dict["Obj"])
		}
		return kidOutcome{drop: gone, replacement: kid, carries: !gone}
	}
	return p.element(ctx, kid, dict, depth)
}

// objectOnGonePage reports whether the object an /OBJR references is an
// annotation no page that stays lists in /Annots (ISO 32000-1, 12.5.2). It
// left with its page, or the operation took it off a page that stays, as a
// link to a page that goes is (see [pageDestOverrides]). Copying the
// reference would copy the annotation, and through its /P or its action the
// page it names.
func (p *structPrune) objectOnGonePage(ctx context.Context, obj ast.PdfObject) bool {
	ref, isRef := obj.(ast.PdfIndirectRef)
	if !isRef || p.keptAnnots == nil || p.keptAnnots[ref.ObjectNum] {
		return false
	}
	target, err := resolveAllocFirst(ctx, p.alloc, p.doc, ref)
	if err != nil {
		return false
	}
	// An annotation dictionary states its /Subtype (Table 164); an XObject an
	// object reference names is a stream, and stays with the content drawing it.
	dict, isDict := target.(ast.PdfDict)
	if !isDict {
		return false
	}
	_, isAnnotation := dict["Subtype"].(ast.PdfName)
	return isAnnotation
}

// element filters one element's own /K and decides whether the element itself
// survives, rewriting it when it does and changed.
//
// An element carries content that stays when its /Pg names a page that stays,
// or a kid of it does: a marked-content sequence or object on such a page (ISO
// 32000-1, 14.7.4), or an element carrying some in turn. One carrying none
// goes once the operation took something from it, its page or a kid: it
// describes nothing the document still holds. An element that lost nothing
// stays, carrying content or not: an empty cell of a table the operation keeps
// is still one of its cells, and a merge, which removes no page, keeps every
// element as it was.
//
// Without dropEmptied, an element goes only when its page is removed and no
// kid outlived it. An element whose /Pg is removed but whose children sit on
// pages that stayed keeps its place and loses only /Pg either way, because
// dropping it would detach those children from the tree, and because /Pg is
// optional (ISO 32000-1, Table 323) and the content it named is gone.
//
// # Corpus evidence
//
//   - govdocs/pdf thread_000_000153.pdf: the empty cells of tables on pages the
//     split left out kept their rows, and their tables, as long as a
//     surviving kid was enough to keep an element: every split of the file
//     carried skeleton tables that failed ISO 14289-1, 7.2 test 42.
//   - All corpora, 1085 tagged files: while a surviving kid kept an element,
//     splitting out page 1 added 7.2 test 42 at PDF/UA-1 and ISO 14289-2,
//     8.2.5.26 test 3 at PDF/UA-2 on 16 files each. Since an element needs
//     content that stays, it adds them on none.
func (p *structPrune) element(ctx context.Context, obj ast.PdfObject, element ast.PdfDict, depth int) kidOutcome {
	// An element named twice answers with the verdict it already reached, so a
	// /K that fans out is pruned once. Only an indirect element can be named
	// twice: one written directly into its parent has no object of its own.
	elemRef, elemIsRef := obj.(ast.PdfIndirectRef)
	if elemIsRef {
		if v, done := p.memo[elemRef.ObjectNum]; done {
			return kidOutcome{drop: v.drop, replacement: obj, carries: v.carries}
		}
		// Recorded before the descent, so an element that names itself below
		// answers "keep" to its own descendant rather than looping.
		p.memo[elemRef.ObjectNum] = structElemVerdict{carries: true}
		p.reached = append(p.reached, elemRef.ObjectNum)
	}

	pageGone := p.pageGone(element)
	kidsObj, hasKids := element["K"]
	kids := p.kids(ctx, elemRef.ObjectNum, kidsObj, pageGone, depth+1)
	survivors := kids.Survivors
	if !hasKids {
		survivors = 0
	}
	_, statesPage := element["Pg"].(ast.PdfIndirectRef)
	carries := statesPage && !pageGone || hasKids && kids.Carries

	var drop bool
	switch {
	case elemIsRef && p.keepAlways[elemRef.ObjectNum]:
	case p.dropEmptied:
		drop = !carries && (pageGone || kids.Dropped > 0)
	default:
		drop = pageGone && survivors == 0
	}
	if elemIsRef {
		p.memo[elemRef.ObjectNum] = structElemVerdict{drop: drop, carries: carries}
	}
	if drop {
		return kidOutcome{drop: true, replacement: obj}
	}
	if !kids.Changed && !pageGone {
		return kidOutcome{replacement: obj, carries: carries}
	}

	newElement := maps.Clone(element)
	if pageGone {
		delete(newElement, "Pg")
	}
	if kids.Changed && !kids.Queued {
		setOrDelete(newElement, "K", kids.Value)
	}
	if elemIsRef {
		p.alloc.AllocAt(elemRef.ObjectNum, newElement)
		return kidOutcome{replacement: obj, carries: carries}
	}
	return kidOutcome{replacement: newElement, replaced: true, carries: carries}
}

// subtree prunes an element the /K walk did not reach, as the root of a
// subtree of its own, and reports whether it is kept. obj must be the
// element's reference. Something other than a structure element is not
// pruned and reports false.
func (p *structPrune) subtree(ctx context.Context, obj ast.PdfObject) bool {
	ref, isRef := obj.(ast.PdfIndirectRef)
	if !isRef {
		return false
	}
	if v, done := p.memo[ref.ObjectNum]; done {
		return !v.drop
	}
	if p.indexed(ref.ObjectNum) {
		return false
	}
	dict, err := p.elementDict(ctx, ref)
	if err != nil || dict == nil {
		return false
	}
	if _, isElement := dict["S"].(ast.PdfName); !isElement {
		return false
	}
	return !p.element(ctx, obj, dict, 0).drop
}

// settle calls each on every element a walk of the prune came to that it has not
// been called on, until none is left: each can reach elements no walk came to
// before, whose own entries reach further.
func (p *structPrune) settle(ctx context.Context, each func(ctx context.Context, num int)) {
	for ; p.settled < len(p.reached) && ctx.Err() == nil; p.settled++ {
		each(ctx, p.reached[p.settled])
	}
}

// refs drops from element num, when the prune kept it, the /Ref entries naming
// elements it dropped (ISO 32000-2, 14.7.2, Table 355). An element /Ref names
// that the walks never reached is pruned as a subtree of its own first. A /Ref
// array written as an object of its own is pruned there, once for all the
// elements that name it.
func (p *structPrune) refs(ctx context.Context, num int) {
	if p.memo[num].drop {
		return
	}
	element, err := resolveDictAllocFirst(ctx, p.alloc, p.doc, ast.PdfIndirectRef{ObjectNum: num})
	if err != nil || element == nil || element["Ref"] == nil {
		return
	}
	array, shared := element["Ref"].(ast.PdfIndirectRef)
	left, done := p.refsLeft[array.ObjectNum]
	if !done {
		targets, err := resolveArrayAllocFirst(ctx, p.alloc, p.doc, element["Ref"])
		if err != nil {
			return
		}
		kept := make(ast.PdfArray, 0, len(targets))
		for _, target := range targets {
			if p.subtree(ctx, target) {
				kept = append(kept, target)
			}
		}
		left = len(kept) > 0 || len(targets) == 0
		if shared {
			p.refsLeft[array.ObjectNum] = left
		}
		switch {
		case len(kept) == len(targets):
		case left && shared:
			p.alloc.AllocAt(array.ObjectNum, kept)
		case left:
			updated := maps.Clone(element)
			updated["Ref"] = kept
			p.alloc.AllocAt(num, updated)
		}
	}
	if left {
		return
	}
	updated := maps.Clone(element)
	delete(updated, "Ref")
	p.alloc.AllocAt(num, updated)
}

// idTree drops from the /IDTree the identifiers of the elements the prune
// dropped (ISO 32000-1, 14.7.2, Table 322). An element it names that the walks
// never reached is pruned as a subtree of its own first. It returns the tree
// to store in the root, whether anything changed, and whether ctx ended the
// walk.
func (p *structPrune) idTree(ctx context.Context, tree ast.PdfObject) (ast.PdfObject, bool, bool) {
	if tree == nil {
		return nil, false, false
	}
	return pruneDestNameTree(ctx, p.alloc, p.doc, tree, dropWhen(func(value ast.PdfObject) bool {
		return !p.subtree(ctx, value)
	}))
}

// parentTree drops the /ParentTree entries whose elements describe removed
// pages.
//
// The number tree maps each /StructParents key back to the elements marked on
// that page (ISO 32000-1, 14.7.4.4). An entry for a removed page still reaches
// its elements, and through their /Pg the page itself, so pruning the /K tree
// alone leaves the page exactly where it was. It returns the tree to store in
// the root, whether anything changed, and whether ctx ended the walk.
func (p *structPrune) parentTree(ctx context.Context, tree ast.PdfObject) (ast.PdfObject, bool, bool) {
	value, changed, err := filterTree(ctx, p.alloc, p.doc, tree, "Nums", func(nums ast.PdfArray) (ast.PdfArray, bool) {
		kept := make(ast.PdfArray, 0, len(nums))
		changed := false
		for i := 0; i+1 < len(nums); i += 2 {
			value, dropped := p.parentTreeValue(ctx, nums[i+1])
			changed = changed || dropped
			if value != nil {
				kept = append(kept, nums[i], value)
			}
		}
		return kept, changed
	})
	return value, changed, err != nil
}

// parentTreeValue filters one /Nums value, which is either a single element or
// an array of them. It returns the replacement and whether anything was
// dropped; a nil replacement means the whole entry goes. An array written as an
// object of its own is filtered once, however many keys hold it.
func (p *structPrune) parentTreeValue(ctx context.Context, value ast.PdfObject) (ast.PdfObject, bool) {
	ref, isRef := value.(ast.PdfIndirectRef)
	if !isRef {
		return p.filterParentTreeValue(ctx, value)
	}
	out, done := p.values[ref.ObjectNum]
	if !done {
		out.value, out.changed = p.filterParentTreeValue(ctx, value)
		p.values[ref.ObjectNum] = out
	}
	return out.value, out.changed
}

func (p *structPrune) filterParentTreeValue(ctx context.Context, value ast.PdfObject) (ast.PdfObject, bool) {
	if arr, err := resolveArrayAllocFirst(ctx, p.alloc, p.doc, value); err == nil {
		kept := make(ast.PdfArray, 0, len(arr))
		for _, entry := range arr {
			if p.parentTreeEntryIsRemoved(ctx, entry) {
				continue
			}
			p.clearGonePgOnAncestors(ctx, entry)
			kept = append(kept, entry)
		}
		if len(kept) == len(arr) {
			return value, false
		}
		if len(kept) == 0 {
			return nil, true
		}
		if ref, isRef := value.(ast.PdfIndirectRef); isRef {
			p.alloc.AllocAt(ref.ObjectNum, kept)
			return value, true
		}
		return kept, true
	}
	if p.parentTreeEntryIsRemoved(ctx, value) {
		return nil, true
	}
	p.clearGonePgOnAncestors(ctx, value)
	return value, false
}

// clearGonePgOnAncestors walks an element's /P chain and drops the /Pg of
// every ancestor that names a page that goes.
//
// The /K walk cannot reach these. A structure tree is meant to be symmetric, but
// real files list an element in /ParentTree whose parent never lists it back in
// /K, so the ancestor is reachable only upwards. It still holds the page: the
// element survives and its /P is a live reference. The ancestor keeps its place
// and loses only /Pg, which is optional (ISO 32000-1, Table 323) and named
// content that is now gone.
//
// # Corpus evidence
//
//   - pdfjs issue18503.pdf: lists an element in /ParentTree whose parent never
//     lists it back in /K, and 22297 bytes of the deleted page came along
//     through that ancestor.
func (p *structPrune) clearGonePgOnAncestors(ctx context.Context, obj ast.PdfObject) {
	current := obj
	for ctx.Err() == nil {
		// One climbed through before had its ancestors cleared then.
		ref, isRef := current.(ast.PdfIndirectRef)
		if !isRef || document.VisitedBefore(ref, p.climbed) {
			return
		}

		element, err := resolveDictAllocFirst(ctx, p.alloc, p.doc, ref)
		if err != nil || element == nil {
			return
		}
		if p.pageGone(element) {
			newElement := maps.Clone(element)
			delete(newElement, "Pg")
			p.alloc.AllocAt(ref.ObjectNum, newElement)
			element = newElement
		}
		current = element["P"]
	}
}

// parentTreeEntryIsRemoved reports whether a /ParentTree value names an element
// the prune dropped. One the /K walk never reached is dropped when its own /Pg
// names a page that goes; the elements it kept have already lost that /Pg.
func (p *structPrune) parentTreeEntryIsRemoved(ctx context.Context, obj ast.PdfObject) bool {
	if ref, isRef := obj.(ast.PdfIndirectRef); isRef {
		if v, decided := p.memo[ref.ObjectNum]; decided {
			return v.drop
		}
	}
	dict, err := resolveDictAllocFirst(ctx, p.alloc, p.doc, obj)
	if err != nil || dict == nil {
		return false
	}
	return p.pageGone(dict)
}
