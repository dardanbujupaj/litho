package mutations

import (
	"context"
	"fmt"
	"iter"
	"slices"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
)

// nameIndex finds, in a list, the entries whose partial name is a piece of a
// fully qualified name. Its zero value holds an empty list.
type nameIndex struct {
	// spans holds the first and the last entry of each partial name, and next
	// the entry of the same name after each entry, 0 after the last.
	spans map[string]nameSpan
	next  []int
	// lengths holds the lengths of the partial names, so that a lookup reads
	// no more of a long name than the names of the list hold.
	lengths map[int]bool
}

// nameSpan is the first and the last entry of one name in a [nameIndex].
type nameSpan struct {
	first, last int
}

// add appends an entry named partial, "" for one without a name.
func (x *nameIndex) add(partial string) {
	if x.spans == nil {
		x.spans, x.lengths = make(map[string]nameSpan), make(map[int]bool)
	}
	at := len(x.next)
	x.next = append(x.next, 0)
	span, named := x.spans[partial]
	if named {
		x.next[span.last] = at
		span.last = at
	} else {
		span = nameSpan{first: at, last: at}
		x.lengths[len(partial)] = true
	}
	x.spans[partial] = span
}

// named returns the entries named one of pieces, which are all different, in
// the order of the list.
func (x *nameIndex) named(pieces iter.Seq[string]) []int {
	var found []int
	for piece := range pieces {
		if !x.lengths[len(piece)] {
			continue
		}
		span, named := x.spans[piece]
		if !named {
			continue
		}
		for at := span.first; at != span.last; at = x.next[at] {
			found = append(found, at)
		}
		found = append(found, span.last)
	}
	slices.Sort(found)
	return found
}

// leadingPieces returns the beginnings of name that end where one of its
// partial names may, before a period or at its end, and the empty name, which
// leaves name to the field's kids. A partial name may hold a period itself.
func leadingPieces(name string) iter.Seq[string] {
	return func(yield func(string) bool) {
		if !yield("") || name == "" {
			return
		}
		for i := 1; i < len(name); i++ {
			if name[i] == '.' && !yield(name[:i]) {
				return
			}
		}
		yield(name)
	}
}

// trailingPieces returns the ends of name that begin where one of its partial
// names may, after a period or at its beginning.
func trailingPieces(name string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for i := len(name) - 1; i >= 0; i-- {
			if name[i] == '.' && !yield(name[i+1:]) {
				return
			}
		}
		yield(name)
	}
}

// fieldList is an array of fields and the index of their partial names.
type fieldList struct {
	fields ast.PdfArray
	names  nameIndex
	// grown is set when [fieldIndex.register] built the array, which nothing
	// else adds to.
	grown bool
}

// placedWidget is a widget annotation of a page and the place of the name of
// its field.
type placedWidget struct {
	annot ast.PdfObject
	place *fieldname.Path
}

// fieldIndex holds what the searches of one run read of the form's fields and
// of the pages' widgets, so that setting each field of a form reads each name
// once. Setting a value renames no field, and a field it registers is added
// with [fieldIndex.register]; an edit that can do more ends the index
// ([fieldIndex.forget]).
type fieldIndex struct {
	// lists holds the arrays searched, by their first entry: an array that
	// was replaced, or read again, is another.
	lists map[*ast.PdfObject]*fieldList
	// widgets holds the pages' annotations in page order, once placed, and
	// leaves the last partial name of each one's field.
	widgets []placedWidget
	leaves  nameIndex
	placed  bool
}

// forget empties the index.
func (x *fieldIndex) forget() {
	*x = fieldIndex{}
}

// list returns the index of fields, which is not empty.
func (x *fieldIndex) list(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, fields ast.PdfArray) (*fieldList, error) {
	if known := x.lists[&fields[0]]; known != nil && len(known.fields) == len(fields) {
		return known, nil
	}
	list, names := &fieldList{fields: fields}, fieldname.NewPartials(ctx, doc)
	for _, obj := range fields {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("searching the form fields: %w", err)
		}
		list.add(ctx, doc, alloc, names, obj)
	}
	if err := ctx.Err(); err != nil {
		// A name the ended context left unread is not one the field lacks.
		return nil, fmt.Errorf("searching the form fields: %w", err)
	}
	if x.lists == nil {
		x.lists = make(map[*ast.PdfObject]*fieldList)
	}
	x.lists[&fields[0]] = list
	return list, nil
}

// add indexes the field obj, the next of the list. One that does not resolve
// counts among those without a name, which every search reads.
func (l *fieldList) add(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, names *fieldname.Partials, obj ast.PdfObject) {
	partial := ""
	if field, err := resolveDictAllocFirst(ctx, alloc, doc, obj); err == nil && field != nil {
		partial = names.Of(obj, field)
	}
	l.names.add(partial)
}

// register returns fields with the root field added at its end, and makes the
// index of fields that of the result. It leaves fields as it is, which the
// document may hold.
func (x *fieldIndex) register(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, fields ast.PdfArray, root ast.PdfIndirectRef) ast.PdfArray {
	var list *fieldList
	if len(fields) > 0 {
		list = x.lists[&fields[0]]
	}
	if list == nil || !list.grown {
		// A clone has its own room to grow.
		fields = slices.Clone(fields)
	}
	if list == nil {
		return append(fields, root)
	}
	delete(x.lists, &list.fields[0])
	fields = append(fields, root)
	list.fields, list.grown = fields, true
	list.add(ctx, doc, alloc, fieldname.NewPartials(ctx, doc), root)
	x.lists[&fields[0]] = list
	return fields
}

// fieldWidgets returns the annotations of the pages whose field may be named
// name, in page order.
func (x *fieldIndex) fieldWidgets(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator, name string) ([]placedWidget, error) {
	if !x.placed {
		if err := x.placeWidgets(ctx, doc, alloc); err != nil {
			return nil, err
		}
	}
	var found []placedWidget
	for _, at := range x.leaves.named(trailingPieces(name)) {
		found = append(found, x.widgets[at])
	}
	return found, nil
}

// placeWidgets reads the annotations of every page.
func (x *fieldIndex) placeWidgets(ctx context.Context, doc *document.Document, alloc *writer.ObjAllocator) error {
	x.widgets, x.leaves = nil, nameIndex{}
	catalog, err := document.ResolveCatalog(ctx, doc)
	if err != nil {
		return nil //nolint:nilerr // No catalog holds no widget, and the caller reports the field as not found.
	}
	pages, err := document.ResolvePages(ctx, doc, catalog)
	if err != nil {
		return nil //nolint:nilerr // No page tree holds no widget, and the caller reports the field as not found.
	}
	places := newWidgetPlaces(ctx, alloc, doc)
	for _, page := range pages {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("setting form field canceled: %w", err)
		}
		annotsObj, ok := latestPageDict(alloc, page)["Annots"]
		if !ok {
			continue
		}
		annots, err := resolveArrayAllocFirst(ctx, alloc, doc, annotsObj)
		if err != nil {
			continue
		}
		for _, annot := range annots {
			place := places.of(annot)
			x.widgets = append(x.widgets, placedWidget{annot: annot, place: place})
			x.leaves.add(place.Partial())
		}
	}
	x.placed = ctx.Err() == nil
	return nil
}
