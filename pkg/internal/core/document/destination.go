package document

import (
	"context"
	"log/slog"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// freeDestSteps is how many links of a chain of destinations are followed
// before what it leads to is kept for the next that names one of them
// ([destinationEnds]). Real documents write one or two.
const freeDestSteps = 8

// destinationEnds keeps what the long chains of destinations of a document lead
// to: every link and every bookmark of a file can name one chain, as long as
// they are many, and following it anew for each would take the square. The zero
// value is ready, and it is safe for concurrent use.
type destinationEnds struct {
	mu          sync.Mutex
	pages       map[int]destinationEnd
	structDests map[destLink]ast.PdfArray
}

// destinationEnd is what [ResolveDestination] returns.
type destinationEnd struct {
	dest ast.PdfObject
	err  error
}

// destLink is a link of a chain [ResolveStructDest] follows: the number of an
// object, or the name of a destination.
type destLink struct {
	num  int
	name ast.PdfObject
}

// ResolveDestination resolves dest to the array, name or string it is, reading
// a dictionary through its /D, or returns nil. A dictionary in /Dest is
// malformed: ISO 32000-1, Table 153 allows an array, a name or a byte string
// there, and an action belongs in /A. Real producers write the action anyway,
// wrapping the destination in << /Type /Action /S /GoTo /D [...] >>, and every
// other reader follows it. /D holds the destination in both the action form and
// the plain << /D ... >> form.
//
// A dictionary whose /D leads back to it holds no destination.
func ResolveDestination(ctx context.Context, doc *Document, dest ast.PdfObject) (ast.PdfObject, error) {
	step := func(dest ast.PdfObject) (ast.PdfObject, destinationEnd, bool) {
		if err := ctx.Err(); err != nil {
			return nil, destinationEnd{err: err}, true
		}
		resolved, err := ResolveObject(ctx, doc, dest)
		if err != nil {
			return nil, destinationEnd{err: err}, true
		}
		dict, isDict := resolved.(ast.PdfDict)
		if !isDict {
			return nil, destinationEnd{dest: resolved}, true
		}
		inner, ok := dict["D"]
		return inner, destinationEnd{}, !ok
	}
	for range freeDestSteps {
		next, end, done := step(dest)
		if done {
			return end.dest, end.err
		}
		dest = next
	}

	ends := &doc.destinations
	ends.mu.Lock()
	defer ends.mu.Unlock()
	if ends.pages == nil {
		ends.pages = make(map[int]destinationEnd)
	}
	end := treewalk.Follow(ctx, ends.pages, dest, func(dest ast.PdfObject) (int, bool) {
		ref, isRef := dest.(ast.PdfIndirectRef)
		return ref.ObjectNum, isRef
	}, step, destinationEnd{})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return end.dest, end.err
}

// ResolveStructDest returns the structure destination dest is, or nil: an array
// whose first element is a structure element (ISO 32000-2, 12.3.2.3), or a
// dictionary carrying one under /SD, a form a named destination's value takes
// (12.3.2). A name or a string stands for the value it names. A dictionary
// with no /SD is read through its /D, as a GoTo action some producers write
// in /Dest is, and as [ResolveDestinationPage] reads one. A destination that
// leads back to itself is none.
func ResolveStructDest(ctx context.Context, doc *Document, dest ast.PdfObject) ast.PdfArray {
	step := func(dest ast.PdfObject) (ast.PdfObject, ast.PdfArray, bool) {
		resolved, err := ResolveObject(ctx, doc, dest)
		if err != nil {
			return nil, nil, true
		}
		var next ast.PdfObject
		switch v := resolved.(type) {
		case ast.PdfName, ast.PdfString:
			next = namedDestination(ctx, doc, v)
		case ast.PdfDict:
			if sd := StructDestArray(ctx, doc, v["SD"]); sd != nil {
				return nil, sd, true
			}
			next = v["D"]
		case ast.PdfArray:
			return nil, StructDestArray(ctx, doc, v), true
		}
		return next, nil, next == nil
	}
	if dest == nil {
		return nil
	}
	for range freeDestSteps {
		next, arr, done := step(dest)
		if done {
			return arr
		}
		dest = next
	}

	ends := &doc.destinations
	ends.mu.Lock()
	defer ends.mu.Unlock()
	if ends.structDests == nil {
		ends.structDests = make(map[destLink]ast.PdfArray)
	}
	return treewalk.Follow(ctx, ends.structDests, dest, func(dest ast.PdfObject) (destLink, bool) {
		switch v := dest.(type) {
		case ast.PdfIndirectRef:
			return destLink{num: v.ObjectNum}, true
		case ast.PdfName, ast.PdfString:
			return destLink{name: v}, true
		}
		return destLink{}, false
	}, step, nil)
}

// namedDestination returns the value a named destination maps to, unresolved,
// or nil. A string names an entry of the /Dests name tree of the catalog's
// /Names, and a name an entry of the catalog's /Dests dictionary (ISO 32000-1,
// 12.3.2.3), each keyed by its bytes.
func namedDestination(ctx context.Context, doc *Document, name ast.PdfObject) ast.PdfObject {
	catalog, err := ResolveCatalog(ctx, doc)
	if err != nil || catalog == nil {
		return nil
	}
	switch v := name.(type) {
	case ast.PdfName:
		dests, err := ResolveDict(ctx, doc, catalog.Dict["Dests"])
		if err != nil || dests == nil {
			return nil
		}
		return dests[v]
	case ast.PdfString:
		names, err := ResolveDict(ctx, doc, catalog.Dict["Names"])
		if err != nil || names == nil {
			return nil
		}
		value, err := LookupNameTree(ctx, doc, names["Dests"], string(v))
		if err != nil {
			doc.Logger.Debug("looking up a named destination", slog.Any("err", err))
			return nil
		}
		return value
	}
	return nil
}

// StructDestArray returns obj as a structure destination: an array whose first
// element is a reference to a structure element, the dictionary carrying /S
// (ISO 32000-1, 14.7.2, Table 323), and whose other elements are the view
// parameters of an explicit destination (ISO 32000-1, 12.3.2.2, Table 151),
// read to the numbers, names and nulls they are. It returns nil for anything
// else, a page destination included.
func StructDestArray(ctx context.Context, doc *Document, obj ast.PdfObject) ast.PdfArray {
	arr, err := ResolveArray(ctx, doc, obj)
	if err != nil || len(arr) == 0 {
		return nil
	}
	ref, isRef := arr[0].(ast.PdfIndirectRef)
	if !isRef {
		return nil
	}
	elem, err := ResolveDict(ctx, doc, ref)
	if err != nil || elem == nil {
		return nil
	}
	if s, err := ResolveName(ctx, doc, elem["S"]); err != nil || s == "" {
		return nil
	}
	out := ast.PdfArray{ref}
	for _, param := range arr[1:] {
		value, err := ResolveObject(ctx, doc, param)
		if err != nil {
			return nil
		}
		switch value.(type) {
		case ast.PdfName, ast.PdfInt, ast.PdfReal, ast.PdfNull:
			out = append(out, value)
		default:
			return nil
		}
	}
	return out
}
