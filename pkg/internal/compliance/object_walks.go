package compliance

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/treewalk"
)

// fieldNode is a form field as [walkFieldTree] reaches it.
type fieldNode[S any] struct {
	field ast.PdfDict
	// objNum is the field's object number, 0 for a direct one.
	objNum int
	// index is its place in the array that lists it.
	index int
	// state is what visiting the field above it returned.
	state S
}

// walkFieldTree calls visit with each dictionary fields, the /Fields of the
// /AcroForm, and the /Kids below it list (ISO 32000-1, 12.7.3.1), a field
// before its kids, and hands what visit returns to them. A field is visited
// once, and a /Kids array written as an object of its own read once
// ([document.VisitedBefore]): kids that list the same object twice, or direct
// ones that each name their own /Kids array again, would otherwise fan out
// 2^depth.
func walkFieldTree[S any](ctx context.Context, doc *document.Document, fields ast.PdfArray, state S, visit func(node fieldNode[S]) S) {
	type listed struct {
		obj   ast.PdfObject
		index int
		state S
	}
	seen := make(map[int]bool)
	push := func(s *treewalk.Stack[listed], fields ast.PdfArray, state S) {
		for i, obj := range fields {
			s.Push(listed{obj, i, state})
		}
	}
	treewalk.Walk(ctx, func(s *treewalk.Stack[listed], at listed) bool {
		if at.index < 0 {
			push(s, fields, state)
			return true
		}
		if document.VisitedBefore(at.obj, seen) {
			return true
		}
		field, err := document.ResolveDict(ctx, doc, at.obj)
		if err != nil || field == nil {
			doc.Logger.Debug("compliance: cannot resolve form field", "index", at.index, "error", err)
			return true
		}
		node := fieldNode[S]{field: field, index: at.index, state: at.state}
		if ref, ok := at.obj.(ast.PdfIndirectRef); ok {
			node.objNum = ref.ObjectNum
		}
		below := visit(node)
		if document.VisitedBefore(field["Kids"], seen) {
			return true
		}
		if kids, err := document.ResolveArray(ctx, doc, field["Kids"]); err == nil {
			push(s, kids, below)
		}
		return true
	}, listed{index: -1})
}

// walkOutlineItems calls visit with each item of the outline whose /First is
// first, an item before the ones below it and those before its /Next (ISO
// 32000-1, 12.3.3). stream is set for an item that is a stream, whose
// dictionary is passed. visit returns false for an object that is no item,
// which ends its list. An item is visited once, which ends a /Next or /First
// cycle.
func walkOutlineItems(ctx context.Context, doc *document.Document, first ast.PdfObject, visit func(item ast.PdfDict, stream bool) bool) {
	visited := make(map[int]bool)
	treewalk.Walk(ctx, func(s *treewalk.Stack[ast.PdfObject], obj ast.PdfObject) bool {
		if document.VisitedBefore(obj, visited) {
			return true
		}
		resolved, err := document.ResolveObject(ctx, doc, obj)
		if err != nil {
			return true
		}
		item, isDict := resolved.(ast.PdfDict)
		if stream, ok := resolved.(ast.PdfStream); ok {
			item = stream.Dict
		}
		if item != nil && visit(item, !isDict) {
			s.Push(item["First"], item["Next"])
		}
		return true
	}, first)
}

// walkActionTree calls visit with the action obj holds, found at location, and
// with every action its /Next runs after it, an action before the ones it
// leads to. ISO 32000-1, 12.6.2, Table 193 lets /Next hold one action
// dictionary or an array of them, so the actions form a tree.
//
// judged records the object numbers of the actions, and of the /Next arrays,
// already walked in this run (see [objectJudgedOnce]): a crafted /Next cycle
// would otherwise never end, and a /Next array that lists the same action
// repeatedly would fan out 2^depth (a denial of service). Only an indirect
// object can be reached twice, so a direct action is always walked, but an
// array written as an object of its own can hold direct actions that each name
// it again. veraPDF judges the direct actions of such an array wherever it is
// reached; litho walks it once, a deliberate divergence and an anti-DoS guard.
func walkActionTree(ctx context.Context, doc *document.Document, obj ast.PdfObject, location string, judged map[int]bool, visit func(action ast.PdfDict, at *treewalk.Path)) {
	type next struct {
		obj ast.PdfObject
		at  *treewalk.Path
	}
	treewalk.Walk(ctx, func(s *treewalk.Stack[next], n next) bool {
		if objectJudgedOnce(n.obj, judged) {
			return true
		}
		// A value that is not a dictionary, such as a destination array under
		// /OpenAction, holds no action.
		action, err := document.ResolveDict(ctx, doc, n.obj)
		if err != nil || action == nil {
			return true
		}
		visit(action, n.at)
		nextObj, ok := action["Next"]
		if !ok {
			return true
		}
		at := n.at.Key(" ", "/Next")
		arr, err := document.ResolveArray(ctx, doc, nextObj)
		if err != nil {
			s.Push(next{nextObj, at})
			return true
		}
		if !objectJudgedOnce(nextObj, judged) {
			for i, item := range arr {
				s.Push(next{item, at.Index(i)})
			}
		}
		return true
	}, next{obj, treewalk.Root(location)})
}
