package mutations

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/semantics"
	"github.com/gotenberg/litho/pkg/models"
)

// OutlineItem is one item of an outline litho writes: its title, the 1-based
// output page it opens, its children, and the structure destination of the
// outline item it was read from.
type OutlineItem struct {
	Title      string
	PageNumber int
	Children   []OutlineItem
	// structDest is the structure destination the item read names (ISO
	// 32000-2, 12.3.2.3), an array in the objects of the document it was read
	// from, nil when it names none. source is that document's index among the
	// documents the output takes pages from.
	structDest ast.PdfArray
	source     int

	// The rest is what the source item carries beyond its title and page
	// (ISO 32000-1, 12.3.3, Table 153), written back by [buildOutlineItems].
	// view is the item's destination past its page: the fit type and its
	// coordinates (12.3.2.2, Table 151), nil when it names no page.
	view ast.PdfArray
	// color and flags are the item's /C and /F, nil when it has none.
	color ast.PdfArray
	flags ast.PdfObject
	// closed is true when the item's /Count is negative: a viewer shows it
	// closed.
	closed bool
	// action is the item's /A when it is an action [carriedActions] carries,
	// unresolved, in the source's objects.
	action ast.PdfObject
	// se is the structure element the item's /SE names, in the source's
	// objects, zero when none.
	se ast.PdfIndirectRef
}

// outlineItems returns bookmarks as outline items naming no structure
// destination.
func outlineItems(bookmarks []models.Bookmark) []OutlineItem {
	if len(bookmarks) == 0 {
		return nil
	}
	out := make([]OutlineItem, len(bookmarks))
	for i, bm := range bookmarks {
		out[i] = OutlineItem{Title: bm.Title, PageNumber: bm.PageNumber, Children: outlineItems(bm.Children)}
	}
	return out
}

// sourceOutline reads doc's outline as the items a split or a merge carries,
// each with the structure destination its outline item names. source is doc's
// index among the documents the output takes pages from, and pages are doc's
// pages.
//
// An item whose only destination is a structure destination names no page, so
// it opens the page its structure element's content begins on, as a reader
// following the structure destination shows (ISO 32000-2, 12.3.2.3).
func sourceOutline(ctx context.Context, doc *document.Document, pages []*document.Page, source int) ([]OutlineItem, error) {
	pageMap := document.BuildPageMap(pages)
	resolve := func(obj ast.PdfObject) ast.PdfObject {
		resolved, err := document.ResolveObject(ctx, doc, obj)
		if err != nil {
			return nil
		}
		return resolved
	}
	starts := newElementPages(resolve)
	actions := &carriedActions{doc: doc, known: make(map[int]bool)}
	return semantics.ResolveOutlineItems(ctx, doc, func(b models.Bookmark, item ast.PdfDict, children []OutlineItem) OutlineItem {
		out := OutlineItem{Title: b.Title, PageNumber: b.PageNumber, Children: children, source: source}
		out.structDest = itemStructDest(ctx, doc, item)
		readItemAttributes(ctx, doc, item, actions, &out)
		if out.PageNumber == 0 && out.structDest != nil {
			if elem, ok := resolve(out.structDest[0]).(ast.PdfDict); ok {
				if page, found := starts.first(ctx, elem); found {
					out.PageNumber = pageMap[page]
				}
			}
		}
		return out
	})
}

// readItemAttributes sets on out what item, an outline item of doc, carries
// beyond its title, page and structure destination: the view its destination
// opens the page at, its colour, its style, whether it is closed, the action
// it runs when no page destination stands for it, and its structure element.
// A value of the wrong type is left out, as a reader leaves it out.
//
// # Corpus evidence
//
//   - All corpora: 15 of 242 files with an outline colour or style items, and
//     a merge and a split wrote every item open on the whole page. Carried,
//     the items of 239 of 241 read as their source's after a merge of each
//     with itself and a split of every page; the other 2 hold items naming a
//     structure element alone, which open the page it begins on.
//   - pdfjs outlines_for_editor.pdf: "External URL", "Remote PDF link" and
//     "Next Page action" lost their URI, GoToR and Named actions in a merge,
//     and a split of every page dropped them.
func readItemAttributes(ctx context.Context, doc *document.Document, item ast.PdfDict, actions *carriedActions, out *OutlineItem) {
	if c, err := document.ResolveArray(ctx, doc, item["C"]); err == nil && len(c) == 3 {
		color := make(ast.PdfArray, 0, 3)
		for _, v := range c {
			n, err := document.ResolveObject(ctx, doc, v)
			if _, isNum := document.Number(n); err != nil || !isNum {
				color = nil
				break
			}
			color = append(color, n)
		}
		out.color = color
	}
	if f, err := document.ResolveObject(ctx, doc, item["F"]); err == nil {
		if _, isInt := f.(ast.PdfInt); isInt {
			out.flags = f
		}
	}
	if n, err := document.ResolveObject(ctx, doc, item["Count"]); err == nil {
		if count, isInt := n.(ast.PdfInt); isInt && count < 0 {
			out.closed = true
		}
	}
	if se, isRef := item["SE"].(ast.PdfIndirectRef); isRef {
		out.se = se
	}

	dest, hasDest := item["Dest"]
	if !hasDest {
		action, err := document.ResolveDict(ctx, doc, item["A"])
		if err != nil || action == nil {
			return
		}
		kind, _ := document.ResolveName(ctx, doc, action["S"])
		if kind != "GoTo" {
			if actions.carried(ctx, action) {
				out.action = item["A"]
			}
			return
		}
		dest = action["D"]
	}
	if arr := itemDestArray(ctx, doc, dest); len(arr) > 1 {
		out.view = destView(ctx, doc, arr[1:])
	}
}

// itemDestArray returns the explicit destination an outline item's
// destination is or names (ISO 32000-1, 12.3.2.2), or nil: a name or a string
// stands for the destination [document.ResolveNamedDest] finds for it, and a
// dictionary for its /D.
func itemDestArray(ctx context.Context, doc *document.Document, dest ast.PdfObject) ast.PdfArray {
	if dest == nil {
		return nil
	}
	resolved, err := document.ResolveDestination(ctx, doc, dest)
	if err != nil {
		return nil
	}
	switch v := resolved.(type) {
	case ast.PdfName:
		arr, _ := document.ResolveNamedDest(ctx, doc, string(v))
		return arr
	case ast.PdfString:
		arr, _ := document.ResolveNamedDest(ctx, doc, string(v))
		return arr
	case ast.PdfArray:
		return v
	}
	return nil
}

// destView returns the view parameters of an explicit destination, its
// elements past the page: a fit type name and the numbers and nulls it takes
// (ISO 32000-1, 12.3.2.2, Table 151), each resolved. It returns nil when one is
// of another type or the first is no name.
func destView(ctx context.Context, doc *document.Document, params ast.PdfArray) ast.PdfArray {
	out := make(ast.PdfArray, 0, len(params))
	for i, param := range params {
		value, err := document.ResolveObject(ctx, doc, param)
		if err != nil {
			return nil
		}
		switch value.(type) {
		case ast.PdfName:
		case ast.PdfInt, ast.PdfReal, ast.PdfNull:
			if i == 0 {
				return nil
			}
		default:
			return nil
		}
		out = append(out, value)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// carriedActions tells which actions of a document its outline items carry. It
// keeps the answer for each action an item leads to: every item of an outline
// can chain to the same actions, as many as there are items.
type carriedActions struct {
	doc *document.Document
	// known holds the answer for each action, and each /Next array, written as
	// an object of its own, by object number.
	known map[int]bool
}

// carried reports whether an outline item's action is one a split or a merge
// writes into its output as the source holds it: one that names nothing in the
// document but files, scripts, sounds and optional content groups, so that a
// copy of it does not drag source pages, annotations, fields or threads into
// the output (ISO 32000-1, 12.6.4, Table 198). The optional content groups a
// SetOCGState action names are the ones the output's /OCProperties carries,
// copied by the same copier. A GoTo action is rewritten instead, at its page in
// the output. Launch and JavaScript actions are carried as a full rewrite of
// the document carries them. A chained /Next is carried only when every action
// of the chain qualifies.
func (c *carriedActions) carried(ctx context.Context, action ast.PdfDict) bool {
	// node is an action, or a /Next array, this call reads: refused once it or
	// one after it is not carried, which above, the nodes leading to it, are then
	// too.
	type node struct {
		num     int
		refused bool
		above   []int
	}
	var nodes []node
	placed := make(map[int]int)
	err := document.Descend(ctx, ast.PdfArray{action}, -1, func(obj ast.PdfObject, above int) (ast.PdfArray, int, error) {
		n := node{above: []int{above}}
		if ref, isRef := obj.(ast.PdfIndirectRef); isRef {
			if carried, known := c.known[ref.ObjectNum]; known {
				nodes[above].refused = nodes[above].refused || !carried
				return nil, 0, nil
			}
			if at, read := placed[ref.ObjectNum]; read {
				nodes[at].above = append(nodes[at].above, above)
				return nil, 0, nil
			}
			n.num = ref.ObjectNum
			placed[n.num] = len(nodes)
		}
		var next ast.PdfArray
		next, n.refused = c.next(ctx, obj)
		nodes = append(nodes, n)
		return next, len(nodes) - 1, ctx.Err()
	})
	if err != nil {
		return false
	}

	var refused []int
	for at := range nodes {
		if nodes[at].refused {
			refused = append(refused, at)
		}
	}
	for len(refused) > 0 {
		at := refused[len(refused)-1]
		refused = refused[:len(refused)-1]
		for _, above := range nodes[at].above {
			if above >= 0 && !nodes[above].refused {
				nodes[above].refused = true
				refused = append(refused, above)
			}
		}
	}
	for _, n := range nodes {
		if n.num != 0 {
			c.known[n.num] = !n.refused
		}
	}
	return !nodes[0].refused
}

// next returns what follows obj, an action or a /Next array: the actions of the
// array, or what the action's /Next names. refused reports that obj is neither,
// or an action that is not carried itself.
func (c *carriedActions) next(ctx context.Context, obj ast.PdfObject) (_ ast.PdfArray, refused bool) {
	resolved, err := document.ResolveObject(ctx, c.doc, obj)
	if err != nil {
		return nil, true
	}
	switch v := resolved.(type) {
	case ast.PdfArray:
		for _, action := range v {
			resolved, err := document.ResolveObject(ctx, c.doc, action)
			if _, isDict := resolved.(ast.PdfDict); err != nil || !isDict {
				return nil, true
			}
		}
		return v, false
	case ast.PdfDict:
		if !carriedKind(ctx, c.doc, v) {
			return nil, true
		}
		next, err := document.ResolveObject(ctx, c.doc, v["Next"])
		if err != nil || isNullEntry(next) {
			return nil, err != nil
		}
		return ast.PdfArray{v["Next"]}, false
	}
	return nil, true
}

// carriedKind reports whether action, its /Next aside, is one [carriedActions]
// carries.
func carriedKind(ctx context.Context, doc *document.Document, action ast.PdfDict) bool {
	kind, _ := document.ResolveName(ctx, doc, action["S"])
	switch kind {
	case "URI", "GoToR", "GoToE", "Launch", "Named", "JavaScript", "SetOCGState", "Trans", "Sound", "ImportData":
		return true
	case "SubmitForm", "ResetForm":
		_, names := action["Fields"]
		return !names
	}
	return false
}

// itemStructDest returns the structure destination an outline item names, or
// nil. A GoTo action's /SD is the one a reader supporting structure
// destinations follows in preference to its /D (ISO 32000-2, 12.6.4.2, Table
// 202). Otherwise the item's destination, its /Dest or its action's /D, is one
// when it is a structure destination itself (see [document.ResolveStructDest]).
func itemStructDest(ctx context.Context, doc *document.Document, item ast.PdfDict) ast.PdfArray {
	dest, hasDest := item["Dest"]
	if !hasDest {
		action, err := document.ResolveDict(ctx, doc, item["A"])
		if err != nil || action == nil {
			return nil
		}
		if s, _ := document.ResolveName(ctx, doc, action["S"]); s != "GoTo" {
			return nil
		}
		if sd := document.StructDestArray(ctx, doc, action["SD"]); sd != nil {
			return sd
		}
		dest = action["D"]
	}
	return document.ResolveStructDest(ctx, doc, dest)
}

// outlineTargets decides the structure destination each item of an outline
// opens beside its page (see [buildOutlineItems]).
//
// ISO 14289-2, 8.8 asks every destination inside the document to be a
// structure destination, and ISO 32000-2, 12.6.4.2 has a GoTo action name one
// under /SD beside the page destination under /D, which a reader supporting
// structure destinations follows instead. An item carries the structure
// element its source item named when the output holds that element. Otherwise
// it opens the first element in the output's logical order whose content
// begins on its page (see [StructPageTargets]): the element a reader following
// the structure destination shows on the page the item opens. That is how an
// item whose element left with its pages keeps one, and how an item that named
// a page alone gains one. An item on a page no element begins on opens the
// page alone.
//
// # Corpus evidence
//
//   - All corpora: a split of page 1 of each of 1124 tagged files added ISO
//     14289-2, 8.8 test 1 to 120 outputs whose source passed it, and a merge of
//     each with the next to 153. 118 of the 120 rebuilt a GoTo action their
//     source already failed test 2 with. With structure destinations, 2 splits
//     and 8 merges add it, their items on pages no element begins on.
//   - pdfjs bug1997343.pdf, bug2009627.pdf: the GoTo actions of their items
//     name a structure destination under /SD, which a split and a merge
//     dropped.
type outlineTargets struct {
	// carry returns the output's copy of a structure element of the source
	// document at index source, and false when the output does not hold it.
	carry func(source int, elem ast.PdfIndirectRef) (ast.PdfIndirectRef, bool)
	// byPage maps an output page's object number to the element its
	// structure destination names.
	byPage map[int]ast.PdfIndirectRef
}

// structDest returns the structure destination item opens on page, or nil.
// The element the item names keeps the view parameters its source gave it,
// and an element found from the page takes view.
func (o *outlineTargets) structDest(item OutlineItem, page ast.PdfIndirectRef, view ast.PdfArray) ast.PdfArray {
	if o == nil {
		return nil
	}
	if len(item.structDest) > 0 {
		if elem, isRef := item.structDest[0].(ast.PdfIndirectRef); isRef {
			if dst, held := o.element(item.source, elem); held {
				out := make(ast.PdfArray, 0, len(item.structDest))
				out = append(out, dst)
				return append(out, item.structDest[1:]...)
			}
		}
	}
	if elem, known := o.byPage[page.ObjectNum]; known {
		out := make(ast.PdfArray, 0, 1+len(view))
		out = append(out, elem)
		return append(out, view...)
	}
	return nil
}

// element returns the output's copy of the structure element elem of the
// source document at index source, and false when the output does not hold
// it or elem is zero.
func (o *outlineTargets) element(source int, elem ast.PdfIndirectRef) (ast.PdfIndirectRef, bool) {
	if o == nil || o.carry == nil || elem.ObjectNum == 0 {
		return ast.PdfIndirectRef{}, false
	}
	return o.carry(source, elem)
}

// outputOutlineTargets returns the [outlineTargets] of a split's or a merge's
// output, whose structure tree root alloc holds at root, or nil when the
// output has no tree. sources are the structure sources the output carries,
// indexed as the documents it takes pages from, nil for one whose structure it
// does not carry.
func outputOutlineTargets(ctx context.Context, alloc *writer.ObjAllocator, root ast.PdfIndirectRef, sources []*structSource) *outlineTargets {
	if root.ObjectNum == 0 {
		return nil
	}
	rootDict, isDict := alloc.Pending()[root.ObjectNum].(ast.PdfDict)
	if !isDict {
		return nil
	}
	return &outlineTargets{
		carry:  carriedElement(sources),
		byPage: StructPageTargets(ctx, AllocResolver(ctx, alloc, nil), rootDict["K"]),
	}
}

// carriedElement returns the carry function of [outlineTargets] for the
// structure sources of a split or a merge, indexed as the output's sources: a
// structure element whose source's prune kept it has the copy its source's
// copier wrote. A source whose structure the output does not carry is nil.
func carriedElement(sources []*structSource) func(int, ast.PdfIndirectRef) (ast.PdfIndirectRef, bool) {
	return func(source int, elem ast.PdfIndirectRef) (ast.PdfIndirectRef, bool) {
		if source < 0 || source >= len(sources) {
			return ast.PdfIndirectRef{}, false
		}
		s := sources[source]
		if s == nil || s.copier == nil || !s.prune.kept(elem.ObjectNum) {
			return ast.PdfIndirectRef{}, false
		}
		dst, copied := s.copier.Mapping()[elem.ObjectNum]
		if !copied {
			return ast.PdfIndirectRef{}, false
		}
		return ast.PdfIndirectRef{ObjectNum: dst}, true
	}
}

// StructPageTargets maps each page's object number to the first structure
// element, in the logical order of the tree under rootK (ISO 32000-1,
// 14.7.2), whose content begins on that page (see [elementPages.first]), read
// through resolve. An element is visited before its kids, so a page names the
// outermost element beginning on it. Only an element written as an object of
// its own can be a destination's target.
func StructPageTargets(ctx context.Context, resolve func(ast.PdfObject) ast.PdfObject, rootK ast.PdfObject) map[int]ast.PdfIndirectRef {
	targets := make(map[int]ast.PdfIndirectRef)
	pages := newElementPages(resolve)
	visited := make(map[int]bool)
	// A /K array written as an object of its own is walked once, as an element
	// is: its direct elements can each name it again as their /K.
	kids := func(kObj ast.PdfObject) ast.PdfArray {
		if _, isArr := resolve(kObj).(ast.PdfArray); isArr && document.VisitedBefore(kObj, visited) {
			return nil
		}
		return pages.kids(kObj)
	}
	// ctx alone ends the walk early, and the callers check it.
	_ = document.Descend(ctx, kids(rootK), struct{}{}, func(kid ast.PdfObject, down struct{}) (ast.PdfArray, struct{}, error) {
		if document.VisitedBefore(kid, visited) {
			return nil, down, nil
		}
		elem, isDict := resolve(kid).(ast.PdfDict)
		if !isDict || !pages.isElement(elem) {
			return nil, down, nil
		}
		if ref, isRef := kid.(ast.PdfIndirectRef); isRef {
			if page, found := pages.first(ctx, elem); found {
				if _, taken := targets[page.ObjectNum]; !taken {
					targets[page.ObjectNum] = ref
				}
			}
		}
		return kids(elem["K"]), down, nil
	})
	return targets
}

// elementPages finds the page a structure element's content begins on,
// reading objects through resolve.
type elementPages struct {
	resolve func(ast.PdfObject) ast.PdfObject
	memo    map[structWalkKey]elementStart
	onPath  map[structWalkKey]bool
}

// elementStart is where an element's content begins: found with the page it
// begins on, or not found, empty telling an element holding no kid from one
// whose first content item names no page.
type elementStart struct {
	page  ast.PdfIndirectRef
	found bool
	empty bool
}

// newElementPages returns an [elementPages] reading objects through resolve.
func newElementPages(resolve func(ast.PdfObject) ast.PdfObject) *elementPages {
	return &elementPages{resolve: resolve, memo: make(map[structWalkKey]elementStart), onPath: make(map[structWalkKey]bool)}
}

// isElement reports whether d is a structure element: a dictionary whose /S
// names its structure type (ISO 32000-1, 14.7.2, Table 323), directly or
// through an indirect reference, which some producers write.
//
// # Corpus evidence
//
//   - govdocs/pdf: 5 tagged files name the type of some of their elements through
//     an indirect reference to a name object, thread_000_000761.pdf 42 of its
//     69, which left 2 pages its outline opens with no element beginning on
//     them.
func (e *elementPages) isElement(d ast.PdfDict) bool {
	_, isName := e.resolve(d["S"]).(ast.PdfName)
	return isName
}

// kids returns the entries of a /K value: the array's, or the one entry it is.
func (e *elementPages) kids(kObj ast.PdfObject) ast.PdfArray {
	switch v := e.resolve(kObj).(type) {
	case nil, ast.PdfNull:
		return nil
	case ast.PdfArray:
		return v
	}
	return ast.PdfArray{kObj}
}

// first returns the page an element's first content item lies on, in the
// order of its /K (ISO 32000-1, 14.7.2): a marked-content identifier lies on
// the element's /Pg, and a marked-content reference or an object reference on
// its own /Pg, else the element's (Tables 323 to 325). A kid element's first
// content item is its own, and a kid element holding no kid is passed over.
// found is false when the first content item names no page, so the page the
// element begins on is not known, and when the element holds none.
func (e *elementPages) first(ctx context.Context, elem ast.PdfDict) (ast.PdfIndirectRef, bool) {
	start := e.start(ctx, elem)
	return start.page, start.found
}

// elementRead is an element [elementPages.start] is reading: its key (see
// [elementPages.key]), the page its /Pg names, the kids left to read, and
// whether it holds none.
type elementRead struct {
	key    structWalkKey
	onPage elementStart
	kids   ast.PdfArray
	empty  bool
}

// key returns what elem, the object num, is remembered under, the zero key when
// nothing can name it twice. An element written directly in another's /K has no
// number, but its own /K can be an array that has one, which the elements it
// holds can name again: it is remembered as that array, read for the page its
// /Pg names.
func (e *elementPages) key(elem ast.PdfDict, num int) structWalkKey {
	if num != 0 {
		return structWalkKey{num: num}
	}
	ref, isRef := elem["K"].(ast.PdfIndirectRef)
	if !isRef {
		return structWalkKey{}
	}
	if _, isArr := e.resolve(ref).(ast.PdfArray); !isArr {
		return structWalkKey{}
	}
	pg, _ := elem["Pg"].(ast.PdfIndirectRef)
	return structWalkKey{num: ref.ObjectNum, page: pg.ObjectNum}
}

// read returns elem, remembered under key, ready to be read.
func (e *elementPages) read(elem ast.PdfDict, key structWalkKey) elementRead {
	if key.num != 0 {
		e.onPath[key] = true
	}
	pg, hasPg := elem["Pg"].(ast.PdfIndirectRef)
	kids := e.kids(elem["K"])
	return elementRead{key: key, onPage: elementStart{page: pg, found: hasPg}, kids: kids, empty: len(kids) == 0}
}

// start is [elementPages.first] telling an empty element apart. The elements
// above the one being read are kept in a slice rather than on the goroutine
// stack: the file sets how deep they nest.
func (e *elementPages) start(ctx context.Context, elem ast.PdfDict) elementStart {
	path := []elementRead{e.read(elem, e.key(elem, 0))}
	for ctx.Err() == nil {
		start, below, key := e.next(&path[len(path)-1])
		if below != nil {
			path = append(path, e.read(below, key))
			continue
		}
		for {
			if key := path[len(path)-1].key; key.num != 0 {
				delete(e.onPath, key)
				e.memo[key] = start
			}
			path = path[:len(path)-1]
			if len(path) == 0 {
				return start
			}
			if start.empty {
				break // The element above goes on with its next kid.
			}
		}
	}
	return elementStart{}
}

// next reads the kids left of r up to the first content item, and returns where
// r starts, or the kid element to read before that is known, with its key.
func (e *elementPages) next(r *elementRead) (start elementStart, below ast.PdfDict, key structWalkKey) {
	for len(r.kids) > 0 {
		kid := r.kids[0]
		r.kids = r.kids[1:]
		if _, isMCID := kid.(ast.PdfInt); isMCID {
			return r.onPage, nil, key
		}
		d, isDict := e.resolve(kid).(ast.PdfDict)
		if !isDict {
			continue
		}
		switch kind, _ := e.resolve(d["Type"]).(ast.PdfName); kind {
		case "MCR", "OBJR":
			if own, has := d["Pg"].(ast.PdfIndirectRef); has {
				return elementStart{page: own, found: true}, nil, key
			}
			return r.onPage, nil, key
		}
		if !e.isElement(d) {
			continue
		}
		ref, _ := kid.(ast.PdfIndirectRef)
		at := e.key(d, ref.ObjectNum)
		if e.onPath[at] {
			return elementStart{}, nil, key
		}
		known, memoised := e.memo[at]
		if memoised && known.empty {
			continue
		}
		if memoised {
			return known, nil, key
		}
		return elementStart{}, d, at
	}
	return elementStart{empty: r.empty}, nil, key
}

// AllocResolver returns a resolve function reading an object from alloc first,
// and from doc when alloc holds none at its number and doc is not nil.
func AllocResolver(ctx context.Context, alloc *writer.ObjAllocator, doc *document.Document) func(ast.PdfObject) ast.PdfObject {
	return func(obj ast.PdfObject) ast.PdfObject {
		ref, isRef := obj.(ast.PdfIndirectRef)
		if !isRef {
			return obj
		}
		if pending, queued := alloc.Pending()[ref.ObjectNum]; queued {
			return pending
		}
		if doc == nil {
			return nil
		}
		resolved, err := document.ResolveObject(ctx, doc, ref)
		if err != nil {
			return nil
		}
		return resolved
	}
}
