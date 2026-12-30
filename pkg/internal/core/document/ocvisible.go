package document

import (
	"context"
	"log/slog"
	"slices"
	"sync"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// OCVisible reports whether optional content oc, the value of an /OC entry
// or of a /Properties entry that marked content tags /OC, is shown under the
// document's default configuration (ISO 32000-1, 8.11.4.3). It reads an
// optional content group (8.11.2.1, Table 98) by its state, and an optional
// content membership dictionary (8.11.2.2, Table 99) by its visibility
// expression /VE when it has a valid one, else by its policy /P (AnyOn by
// default) over the groups its /OCGs names.
//
// Anything else is shown, as viewers show it: an absent or unresolvable
// entry, a dictionary of another type, and a membership dictionary naming no
// group, which Table 99 says has no effect.
func OCVisible(ctx context.Context, doc *Document, oc ast.PdfObject) bool {
	if oc == nil {
		return true
	}
	dict, err := ResolveDict(ctx, doc, oc)
	if err != nil {
		doc.Logger.Debug("resolving optional content", slog.Any("err", err))
	}
	if dict == nil {
		return true
	}
	t, err := ResolveName(ctx, doc, dict["Type"])
	if err != nil {
		doc.Logger.Debug("resolving optional content /Type", slog.Any("err", err))
	}
	switch t {
	case "OCG":
		return groupVisible(oc, doc.OCConfig)
	case "OCMD":
		return doc.visibility.membership(ctx, doc, oc, dict)
	}
	return true
}

// PropertiesOCs maps the names the /Properties of resources gives optional
// content groups and membership dictionaries to their visibility
// ([OCVisible]), which a content walker reads when BDC marks content /OC
// (ISO 32000-1, 8.11.3.2). An entry of another type is left out: the
// content it marks is shown. It returns nil for resources without /Properties.
func PropertiesOCs(ctx context.Context, doc *Document, resources ast.PdfDict) map[string]bool {
	props, err := ResolveDict(ctx, doc, resources["Properties"])
	if err != nil {
		doc.Logger.Debug("resolving resource /Properties", slog.Any("err", err))
	}
	if len(props) == 0 {
		return nil
	}
	out := make(map[string]bool, len(props))
	for k, v := range props {
		dict, err := ResolveDict(ctx, doc, v)
		if err != nil {
			doc.Logger.Debug("resolving property list", slog.String("name", string(k)), slog.Any("err", err))
		}
		if dict == nil {
			continue
		}
		t, err := ResolveName(ctx, doc, dict["Type"])
		if err != nil {
			doc.Logger.Debug("resolving property list /Type", slog.String("name", string(k)), slog.Any("err", err))
		}
		if t == "OCG" || t == "OCMD" {
			out[string(k)] = OCVisible(ctx, doc, v)
		}
	}
	return out
}

// groupVisible reads the state of the optional content group oc under cfg
// (ISO 32000-1, 8.11.4.3, Table 101): /OFF, then /ON, then /BaseState. A
// group written as a direct object, which no /ON or /OFF array can name,
// takes the base state.
func groupVisible(oc ast.PdfObject, cfg *OCConfig) bool {
	if cfg == nil {
		return true
	}
	if ref, ok := oc.(ast.PdfIndirectRef); ok {
		switch {
		case cfg.Off[ref.ObjectNum]:
			return false
		case cfg.On[ref.ObjectNum]:
			return true
		}
	}
	return cfg.BaseState != "OFF"
}

// visibilityStates keeps the state of each membership dictionary and of each
// visibility expression a document writes as an object of its own, by object
// number: every form XObject and annotation of a file can name the same one, as
// long as they are many. The zero value is ready, and it is safe for concurrent
// use.
type visibilityStates struct {
	mu          sync.Mutex
	members     map[int]bool
	expressions map[int]veValue
}

// membership is [membershipVisible] of dict, which oc names or is.
func (s *visibilityStates) membership(ctx context.Context, doc *Document, oc ast.PdfObject, dict ast.PdfDict) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.members == nil {
		s.members, s.expressions = make(map[int]bool), make(map[int]veValue)
	}
	ref, isRef := oc.(ast.PdfIndirectRef)
	if visible, known := s.members[ref.ObjectNum]; isRef && known {
		return visible
	}
	visible := membershipVisible(ctx, doc, dict)
	if isRef && ctx.Err() == nil {
		s.members[ref.ObjectNum] = visible
	}
	return visible
}

// membershipVisible evaluates the optional content membership dictionary
// dict (ISO 32000-1, 8.11.2.2, Table 99). /VE, when present and valid, takes
// precedence over /OCGs and /P. The caller holds the lock of
// [Document.visibility].
//
// # Corpus evidence
//
//   - pdfjs issue269_2: marks all its layers through membership
//     dictionaries and shows two of them. Read as shown, every layer
//     painted in litho's renderer, and the clips a redaction wraps hidden
//     fills in changed what the stack of hidden layers composed: 610 and
//     357 pixels outside the region on litho's rendering of the p1-quarter
//     and p1-band redactions, none on poppler's or PDFium's.
//   - All corpora, the 168 PDFs with /OCProperties, pages 1 to 3: 5 pages
//     change, pdfjs issue269_2, issue12007_reduced, issue12716 page 2,
//     visibility_expressions and pdf20 pdf20-utf8-test, each from apart
//     from poppler 26.09.0 to matching it by the render cell's bars.
func membershipVisible(ctx context.Context, doc *Document, dict ast.PdfDict) bool {
	if ve, ok := dict["VE"]; ok {
		ev := veEvaluator{ctx: ctx, doc: doc, done: doc.visibility.expressions, open: make(map[int]bool)}
		if visible, valid := ev.eval(ve); valid {
			return visible
		}
	}
	var states []bool
	ocgs, err := ResolveObject(ctx, doc, dict["OCGs"])
	if err != nil {
		doc.Logger.Debug("resolving membership /OCGs", slog.Any("err", err))
		return true
	}
	switch v := ocgs.(type) {
	case ast.PdfDict:
		if state, ok := groupState(ctx, doc, dict["OCGs"]); ok {
			states = append(states, state)
		}
	case ast.PdfArray:
		// Table 99: a null entry, or one that is no group, is ignored.
		for _, item := range v {
			if state, ok := groupState(ctx, doc, item); ok {
				states = append(states, state)
			}
		}
	}
	if len(states) == 0 {
		return true
	}
	policy, err := ResolveName(ctx, doc, dict["P"])
	if err != nil {
		doc.Logger.Debug("resolving membership /P", slog.Any("err", err))
	}
	switch policy {
	case "AllOn":
		return !slices.Contains(states, false)
	case "AnyOff":
		return slices.Contains(states, false)
	case "AllOff":
		return !slices.Contains(states, true)
	}
	// AnyOn is the default, and Table 99 names no other policy.
	return slices.Contains(states, true)
}

// groupState returns the state of obj when it is an optional content group.
func groupState(ctx context.Context, doc *Document, obj ast.PdfObject) (bool, bool) {
	d, err := ResolveDict(ctx, doc, obj)
	if err != nil {
		doc.Logger.Debug("resolving optional content group", slog.Any("err", err))
	}
	if d == nil {
		return false, false
	}
	t, err := ResolveName(ctx, doc, d["Type"])
	if err != nil {
		doc.Logger.Debug("resolving optional content group /Type", slog.Any("err", err))
	}
	if t != "OCG" {
		return false, false
	}
	return groupVisible(obj, doc.OCConfig), true
}

// veExpression is a visibility expression being evaluated: its operator, the
// operands left to evaluate, the value of those before them, and the object
// number of the array, 0 when it is written directly in another.
type veExpression struct {
	op       ast.PdfName
	operands ast.PdfArray
	value    bool
	num      int
}

// veValue is the value of a visibility expression, valid false when it is
// malformed.
type veValue struct{ value, valid bool }

// veEvaluator evaluates a visibility expression (ISO 32000-1, 8.11.2.2,
// Table 99, /VE): an array whose first element is /And, /Or or /Not and
// whose operands are optional content groups or expressions. An expression
// written as an object of its own may be shared: done keeps its value, so
// each is evaluated once however often it is named, and open holds those
// being evaluated, so one that names itself is read as malformed.
type veEvaluator struct {
	// ctx belongs to the one [membershipVisible] call that builds the
	// evaluator, which does not outlive it.
	ctx  context.Context
	doc  *Document
	done map[int]veValue
	open map[int]bool
}

// eval returns the value of the expression obj, and false as its second result
// when it, or an operand at any depth of it, is malformed. The expressions
// around the one being read are kept in a slice rather than on the goroutine
// stack: the file sets how deep they nest.
func (e *veEvaluator) eval(obj ast.PdfObject) (bool, bool) {
	var around []veExpression
	for {
		value, inner, valid := e.operand(obj)
		if !valid {
			// The expressions around a malformed one are malformed with it.
			if e.ctx.Err() == nil {
				for _, x := range around {
					e.keep(x.num, veValue{})
				}
			}
			return false, false
		}
		if inner.op != "" {
			around = append(around, inner)
		}
		for {
			if len(around) == 0 {
				return value, true
			}
			top := &around[len(around)-1]
			if inner.op == "" {
				top.take(value)
			}
			inner.op = ""
			if len(top.operands) > 0 {
				obj, top.operands = top.operands[0], top.operands[1:]
				break
			}
			value = top.value
			delete(e.open, top.num)
			e.keep(top.num, veValue{value, true})
			around = around[:len(around)-1]
		}
	}
}

// keep records the value of the expression num, 0 for one that is no object of
// its own.
func (e *veEvaluator) keep(num int, v veValue) {
	if num != 0 {
		e.done[num] = v
	}
}

// take combines the value of the next operand of x with those before it.
func (x *veExpression) take(value bool) {
	switch x.op {
	case "Not":
		x.value = !value
	case "And":
		x.value = x.value && value
	case "Or":
		x.value = x.value || value
	}
}

// operand returns the value of the expression or operand obj when it is a
// group or an expression evaluated before, and otherwise the expression to
// evaluate. valid is false when obj is malformed.
func (e *veEvaluator) operand(obj ast.PdfObject) (value bool, inner veExpression, valid bool) {
	if e.ctx.Err() != nil {
		return false, inner, false
	}
	ref, isRef := obj.(ast.PdfIndirectRef)
	if isRef {
		if v, ok := e.done[ref.ObjectNum]; ok {
			return v.value, inner, v.valid
		}
		if e.open[ref.ObjectNum] {
			return false, inner, false
		}
	}
	resolved, err := ResolveObject(e.ctx, e.doc, obj)
	if err != nil {
		e.doc.Logger.Debug("resolving visibility expression", slog.Any("err", err))
		return false, inner, false
	}
	if _, isDict := resolved.(ast.PdfDict); isDict {
		value, valid = groupState(e.ctx, e.doc, obj)
		return value, inner, valid
	}
	arr, _ := resolved.(ast.PdfArray)
	if len(arr) < 2 {
		return false, inner, false
	}
	op, err := ResolveName(e.ctx, e.doc, arr[0])
	if err != nil {
		e.doc.Logger.Debug("resolving visibility expression operator", slog.Any("err", err))
	}
	switch op {
	case "Not":
		if len(arr) != 2 {
			return false, inner, false
		}
	case "And", "Or":
	default:
		return false, inner, false
	}
	if isRef {
		e.open[ref.ObjectNum] = true
	}
	return false, veExpression{op: op, operands: arr[1:], value: op == "And", num: ref.ObjectNum}, true
}
