package typography

import (
	"context"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// unreadUse is the use of a form nothing is known of, which is run.
var unreadUse = graphics.FormUse{Marks: graphics.FormAlwaysRuns, Height: 1}

// openForm is a form [formUse] is reading.
type openForm struct {
	objNum int
	use    graphics.FormUse
	// xobjects is the /XObject of the form's own resources, nil when it has
	// none.
	xobjects ast.PdfDict
	inherits bool // no /Resources: its names resolve in its caller's
	ops      []content.Operation
	next     int // the operation to read next
	saved    int // the q without a Q so far
}

// formUse returns what drawing target does to machine: what the form's content
// and that of the forms it draws hold. Each form is read once per document, or
// once per page for one an edit staged, however many Do operators draw it and
// from wherever: forms nest as a graph, and following each path through it takes
// time that grows as a power of the forms.
//
// A form it cannot answer for, one that draws itself among them, is
// [graphics.FormAlwaysRuns], and so is every form that draws it, whichever is
// read first. It reads forms the extraction may not, one in optional content
// that is off or an annotation's appearance, so its answer errs to running the
// form. A limit that refuses the content of a form ends nothing here: the
// extraction meets it if it draws the form. Only a done ctx is an error.
//
// The forms being read are kept in a slice, not on Go's stack: a chain of forms
// is as long as the file makes it.
func formUse(ctx context.Context, doc *document.Document, machine *graphics.Machine, target ast.PdfIndirectRef) (graphics.FormUse, error) {
	variant := formOpsVariant(ctx)
	known := func(objNum int) (graphics.FormUse, bool) {
		if len(machine.Staged) > 0 {
			use, ok := machine.StagedForms[objNum]
			return use, ok
		}
		cached, ok := doc.CachedFormUse(objNum, variant)
		if !ok {
			return graphics.FormUse{}, false
		}
		use, ok := cached.(graphics.FormUse)
		return use, ok
	}
	keep := func(objNum int, use graphics.FormUse) {
		if len(machine.Staged) == 0 {
			doc.SetCachedFormUse(objNum, variant, use)
			return
		}
		if machine.StagedForms == nil {
			machine.StagedForms = make(map[int]graphics.FormUse)
		}
		machine.StagedForms[objNum] = use
	}

	if use, ok := known(target.ObjectNum); ok {
		return use, nil
	}
	var open []*openForm
	reading := make(map[int]bool)
	enter := func(ref ast.PdfIndirectRef) error {
		form, use, err := readFormUse(ctx, doc, machine, ref)
		if err != nil {
			return err
		}
		if form == nil {
			keep(ref.ObjectNum, use)
			return nil
		}
		reading[ref.ObjectNum] = true
		open = append(open, form)
		return nil
	}
	if err := enter(target); err != nil {
		return graphics.FormUse{}, err
	}
	for steps := 1; len(open) > 0; steps++ {
		if steps%100 == 0 {
			if err := ctx.Err(); err != nil {
				return graphics.FormUse{}, err
			}
		}
		f := open[len(open)-1]
		if f.next == len(f.ops) {
			if f.saved > 0 {
				f.use.Marks |= graphics.FormAlwaysRuns
			}
			delete(reading, f.objNum)
			keep(f.objNum, f.use)
			open = open[:len(open)-1]
			continue
		}
		op := f.ops[f.next]
		switch op.Operator {
		case "q":
			f.saved++
		case "Q":
			if f.saved--; f.saved < 0 {
				f.use.Marks |= graphics.FormAlwaysRuns
				f.saved = 0
			}
		case "Do":
			ref, named := f.draws(op)
			switch use, ok := known(ref.ObjectNum); {
			case f.inherits, named && ref.ObjectNum == 0, named && reading[ref.ObjectNum]:
				f.use.Draw(unreadUse)
			case !named:
				f.use.Marks |= graphics.FormPaintsImages
			case ok:
				f.use.Draw(use)
			default:
				// The operation is read again once the form it draws is.
				if err := enter(ref); err != nil {
					return graphics.FormUse{}, err
				}
				continue
			}
		default:
			f.use.Run(op)
		}
		f.next++
	}
	use, _ := known(target.ObjectNum)
	return use, nil
}

// draws returns the XObject op, a Do of the form, draws, and whether its name
// finds one. The reference is zero for one the resources hold directly.
func (f *openForm) draws(op content.Operation) (ast.PdfIndirectRef, bool) {
	if len(op.Operands) == 0 {
		return ast.PdfIndirectRef{}, false
	}
	name, ok := op.Operands[0].(ast.PdfName)
	if !ok {
		return ast.PdfIndirectRef{}, false
	}
	target, ok := f.xobjects[name]
	ref, _ := target.(ast.PdfIndirectRef)
	return ref, ok
}

// readFormUse starts the reading of the XObject at ref, or returns its use when
// it is no form [formUse] can follow: an image, an XObject or a form that does
// not read.
func readFormUse(ctx context.Context, doc *document.Document, machine *graphics.Machine, ref ast.PdfIndirectRef) (*openForm, graphics.FormUse, error) {
	// What a limit refuses here ends this reading alone.
	inner, _ := limits.Whole(ctx)
	stream, err := document.ResolveStream(inner, doc, machine.StagedObject(ref))
	if ctx.Err() != nil {
		return nil, graphics.FormUse{}, ctx.Err()
	}
	if err != nil || stream.Dict == nil {
		return nil, unreadUse, nil //nolint:nilerr // the extraction meets the error when it draws the XObject
	}
	subtype, err := document.ResolveName(inner, doc, stream.Dict["Subtype"])
	if err != nil {
		return nil, unreadUse, nil //nolint:nilerr // the extraction meets the error when it draws the XObject
	}
	if subtype != "Form" {
		return nil, graphics.FormUse{Marks: graphics.FormPaintsImages}, nil
	}
	f := &openForm{objNum: ref.ObjectNum, use: graphics.FormUse{Height: 1}, inherits: true}
	resources, err := document.ResolveDict(inner, doc, machine.StagedObject(stream.Dict["Resources"]))
	if err == nil && resources != nil {
		f.inherits = false
		f.xobjects, err = document.ResolveDict(inner, doc, machine.StagedObject(resources["XObject"]))
	}
	if err == nil {
		var parsed parsedForm
		if parsed, err = parseFormOps(inner, doc, machine, ref, stream); err == nil {
			f.ops = parsed.ops
			return f, graphics.FormUse{}, nil
		}
	}
	if ctx.Err() != nil {
		return nil, graphics.FormUse{}, ctx.Err()
	}
	return nil, unreadUse, nil
}
