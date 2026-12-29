package document

import (
	"context"
	"errors"
	"log/slog"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// docPart is what one node of the document part hierarchy (ISO 32000-2, 14.12)
// adds to the metadata its pages inherit. A node without a /DPM adds nothing
// and has no docPart: its pages and kids take their ancestor's.
type docPart struct {
	parent   *docPart
	metadata map[string]string
}

// PartMetadata returns the Document Part Metadata (DPM) of page: the string
// and name entries of the /DPM of the document part that lists it, with those
// it inherits from the parts above, the nearest one winning. A page no part
// lists takes the entries of the part its own /DPart names. The map is the
// caller's own, and nil when there is no entry.
//
// The hierarchy is walked by the first call and kept as the file states it,
// each part with its own entries: a map for each page of all it inherits grows
// with the square of the file, for a caller that may ask for none. A call that
// ctx ends keeps nothing. Safe for concurrent use.
func (d *Document) PartMetadata(ctx context.Context, page *Page) (map[string]string, error) {
	listed := d.docParts.Load()
	if listed == nil {
		parts, err := d.walkDocParts(ctx)
		if err != nil {
			return nil, err
		}
		listed = &parts
		d.docParts.Store(listed)
	}
	part, ok := (*listed)[page.Ref.ObjectNum]
	if !ok {
		dict, err := ResolveDict(ctx, d, page.Dict["DPart"])
		if err != nil {
			d.Logger.Debug("resolving page /DPart dict", slog.Any("err", err))
		}
		part = d.docPart(ctx, dict, nil)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	var all map[string]string
	for ; part != nil; part = part.parent {
		for k, v := range part.metadata {
			if _, nearer := all[k]; nearer {
				continue
			}
			if all == nil {
				all = make(map[string]string, len(part.metadata))
			}
			all[k] = v
		}
	}
	return all, nil
}

// partKids is the kids of a document part the walk has yet to reach, and the
// metadata they inherit.
type partKids struct {
	kids ast.PdfArray
	part *docPart
}

// walkDocParts returns the document part of each page the catalog's /DPartRoot
// hierarchy lists, by the page's object number. What does not read is left out
// and logged at Debug. The only error is that of ctx.
//
// The walk holds its own stack: a file sets the depth of the hierarchy, and a
// goroutine stack that runs out ends the process, which no recover catches. It
// enters each node once, and each /K array written as an object of its own:
// direct nodes that each name their own array again close a cycle through no
// node's object number.
func (d *Document) walkDocParts(ctx context.Context) (map[int]*docPart, error) {
	listed := make(map[int]*docPart)
	root, err := d.docPartRoot(ctx)
	if err != nil {
		d.Logger.Debug("resolving the document part hierarchy", slog.Any("err", err))
	}
	if root == nil {
		return listed, ctx.Err()
	}

	visited := make(map[int]bool)
	var stack []partKids
	enter := func(obj ast.PdfObject, node ast.PdfDict, inherited *docPart) {
		for node != nil && !VisitedBefore(obj, visited) {
			inherited = d.docPart(ctx, node, inherited)
			obj = node["K"]
			resolved, err := ResolveObject(ctx, d, obj)
			if err != nil {
				d.Logger.Debug("resolving DPart /K object", slog.Any("err", err))
			}
			if kids, ok := resolved.(ast.PdfArray); ok {
				if len(kids) > 0 && !VisitedBefore(obj, visited) {
					stack = append(stack, partKids{kids: kids, part: inherited})
				}
				return
			}
			node, _ = resolved.(ast.PdfDict) //nolint:errcheck // a /K that is neither an array nor a node ends the branch.
			if ctx.Err() != nil {
				return
			}
		}
	}
	enter(root.obj, root.dict, nil)
	for len(stack) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		top := &stack[len(stack)-1]
		kid, part := top.kids[0], top.part
		// The last kid takes its parent's place, so that a chain of single
		// kids needs no room.
		if top.kids = top.kids[1:]; len(top.kids) == 0 {
			stack = stack[:len(stack)-1]
		}
		node, err := ResolveDict(ctx, d, kid)
		if err != nil {
			d.Logger.Debug("resolving DPart kid dict", slog.Any("err", err))
		}
		if node == nil {
			continue
		}
		kind, err := ResolveName(ctx, d, node["Type"])
		if err != nil {
			d.Logger.Debug("resolving DPart kid type", slog.Any("err", err))
		}
		if kind != "Page" {
			enter(kid, node, part)
			continue
		}
		if ref, ok := kid.(ast.PdfIndirectRef); ok && ref.ObjectNum != 0 {
			listed[ref.ObjectNum] = part
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return listed, nil
}

// partRoot is the root of the document part hierarchy, as the catalog names it
// and resolved.
type partRoot struct {
	obj  ast.PdfObject
	dict ast.PdfDict
}

// docPartRoot returns the root of the document part hierarchy, and nil for a
// document without one.
func (d *Document) docPartRoot(ctx context.Context) (*partRoot, error) {
	catalog, err := ResolveCatalog(ctx, d)
	if err != nil {
		return nil, err
	}
	obj, ok := catalog.Dict["DPartRoot"]
	if !ok {
		return nil, nil
	}
	dict, err := ResolveDict(ctx, d, obj)
	if err != nil {
		return nil, err
	}
	if dict == nil {
		return nil, errors.New("/DPartRoot is not a dictionary")
	}
	return &partRoot{obj: obj, dict: dict}, nil
}

// docPart returns the document part node adds below inherited, and inherited
// itself when node has no /DPM with a string or name entry.
func (d *Document) docPart(ctx context.Context, node ast.PdfDict, inherited *docPart) *docPart {
	dict, err := ResolveDict(ctx, d, node["DPM"])
	if err != nil {
		d.Logger.Debug("resolving DPart /DPM dict", slog.Any("err", err))
	}
	var metadata map[string]string
	set := func(k ast.PdfName, v string) {
		if metadata == nil {
			metadata = make(map[string]string, len(dict))
		}
		metadata[string(k)] = v
	}
	for k, v := range dict {
		value, err := ResolveObject(ctx, d, v)
		if err != nil {
			d.Logger.Debug("resolving DPM value", slog.String("key", string(k)), slog.Any("err", err))
		}
		switch value := value.(type) {
		case ast.PdfString:
			set(k, DecodePdfString(value))
		case ast.PdfName:
			set(k, string(value))
		}
	}
	if metadata == nil {
		return inherited
	}
	return &docPart{parent: inherited, metadata: metadata}
}
