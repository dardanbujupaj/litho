package formfield

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/detmath"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/numeric"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// Control is one form control of a source document.
type Control struct {
	// ID is the ID of the control's layout node, from [NodeID]. The node
	// has the Role Form, so what it shows hangs from a Form structure
	// element of its own.
	ID string
	// Field is the field the control becomes, its Rect, Appearance,
	// OffAppearance and Parent left to [Attach].
	Field typeset.Field
	// Box takes the widget's rectangle from the node's box, for a control
	// of a size of its own laid out as an inline block; false takes it
	// from what the control shows, for a control whose content flows with
	// the text.
	Box bool
	// Other, when not nil, returns the appearance of the state a check box
	// or a radio button does not show, from the fragments of the state it
	// shows, in page coordinates, and the widget's rectangle. nil draws
	// nothing for that state.
	Other func(shown []typeset.Fragment, r typeset.Rect, m *typeset.Measurer) []typeset.Fragment
}

// Printed returns the PrintField attributes of the Form element of a
// control that becomes the field f, or prints as it would show: the
// attributes a reader of the structure tree finds where no widget is
// (ISO 32000-1, 14.8.5.6, Table 348). A text field, a drop-down list and
// a combo box show their value as text, the tv role; a list box takes
// [typeset.PrintList]; a check box and a radio button take cb and rb with
// their state, on or off. The description is the one the field's
// alternate name would carry: f's Description, else its Name.
func Printed(f *typeset.Field) typeset.PrintField {
	pf := typeset.PrintField{Role: typeset.PrintText, Desc: f.Description}
	if pf.Desc == "" {
		pf.Desc = f.Name
	}
	switch f.Kind {
	case typeset.FieldCheckBox, typeset.FieldRadio:
		pf.Role, pf.Checked = typeset.PrintCheckBox, typeset.CheckOff
		if f.Kind == typeset.FieldRadio {
			pf.Role = typeset.PrintRadio
		}
		if f.Checked {
			pf.Checked = typeset.CheckOn
		}
	case typeset.FieldList:
		pf.Role = typeset.PrintList
	case typeset.FieldText, typeset.FieldCombo:
	}
	return pf
}

// Cost returns what a control of the field f holds of the memory budget: the
// control and the options and the value a converter gathered for it.
func Cost(f *typeset.Field) int64 {
	return int64(unsafe.Sizeof(Control{})) + int64(len(f.Options))*int64(unsafe.Sizeof("")) + int64(len(f.Value))
}

// idPrefix starts the IDs [NodeID] makes: a control character no XML
// document holds (XML 1.0, 2.2), so no ID the source names collides.
const idPrefix = "\x1fform-"

// NodeID returns the ID of the layout node of the n-th control.
func NodeID(n int) string {
	return idPrefix + strconv.Itoa(n)
}

// formElem is a Form structure element of the layout and where its
// content first lands.
type formElem struct {
	elem *typeset.StructElem
	// page is the 0-based page of its first fragment, -1 for none.
	page int
	// at is the origin of its first fragment, in page coordinates.
	at typeset.Point
	// pages counts the pages its content lands on.
	pages int
	taken bool
	// order is the element's place in the structure tree.
	order int
}

// formIndex holds the Form elements of a page by the square of the page
// their first fragment starts in ([cellSide]).
type formIndex map[[2]int][]*formElem

// cellSide is the side in points of the squares of a [formIndex]: a control
// that flows with the text is searched in one or two.
const cellSide = 64

// cell returns the square of the page v lies in along an axis.
func cell(v float64) int {
	return int(math.Floor(max(-1e6, min(v, 2e6)) / cellSide)) // fits int: clamped on the line
}

// add adds f to the index.
func (x formIndex) add(f *formElem) {
	k := [2]int{cell(f.at.X), cell(f.at.Y)}
	x[k] = append(x[k], f)
}

// nearest returns the element of the index not taken whose first fragment
// starts in area, the nearest to p, the first of the tree of those as near,
// nil for none. It drops the taken elements it meets.
func (x formIndex) nearest(area typeset.Rect, p typeset.Point) *formElem {
	var best *formElem
	bestD := math.Inf(1)
	look := func(k [2]int) {
		forms := x[k]
		for i := 0; i < len(forms); i++ {
			f := forms[i]
			if f.taken {
				forms[i] = forms[len(forms)-1]
				forms = forms[:len(forms)-1]
				i--
				continue
			}
			if f.at.X < area.X || f.at.X > area.X+area.Width || f.at.Y < area.Y || f.at.Y > area.Y+area.Height {
				continue
			}
			if d := detmath.Hypot(f.at.X-p.X, f.at.Y-p.Y); d < bestD || d == bestD && f.order < best.order {
				best, bestD = f, d
			}
		}
		if len(forms) < len(x[k]) {
			x[k] = forms
		}
	}
	x0, x1, y0, y1 := cell(area.X), cell(area.X+area.Width), cell(area.Y), cell(area.Y+area.Height)
	if (x1-x0+1)*(y1-y0+1) > len(x) { // fits int: each side at most 3e6/cellSide squares
		for k := range x {
			if k[0] >= x0 && k[0] <= x1 && k[1] >= y0 && k[1] <= y1 {
				look(k)
			}
		}
		return best
	}
	for i := x0; i <= x1; i++ {
		for j := y0; j <= y1; j++ {
			look([2]int{i, j})
		}
	}
	return best
}

// walkCheck is how many fragments or elements a walk visits between two
// checks of the context.
const walkCheck = 4096

// The room [attach] searches for the first fragment of a control that
// flows with the text, in points from its node's anchor: the first glyph
// starts where the inline box does, within flowSlack, its baseline below
// the box's top by at most maxBaselineDrop, a line of the largest text.
const (
	flowSlack       = 2
	maxBaselineDrop = 48
)

// Attach makes the controls into the form fields of the pages of res: for
// each control whose content landed on one page, it takes that content off
// the page (typeset.TakeContent) into the field's appearance, with the
// field's rectangle, and appends the field to the page's Fields, in the
// order of controls. A control whose Form element it does not find, whose
// content spans pages, or that shows nothing it can measure, stays printed
// as it is, with no field; missed counts those. A control past
// [typeset.MaxFieldsPerPage] fields on its page or [typeset.MaxFields] in
// the document stays printed as it is too, as a sheet's and a slide's do,
// rather than failing the conversion; capped counts those, for the
// converter to warn with [CapMessage]. It fails with an error wrapping
// typeset.ErrInvalidFont when a face the controls show does not load,
// which the PDF backend refuses too, and with ctx's error once ctx ends,
// the fields attached so far left in place.
func Attach(ctx context.Context, res *layout.Result, controls []*Control) (missed int, err error) {
	if len(controls) == 0 || res == nil || res.Structure == nil {
		return len(controls), nil
	}
	forms, owner, err := formElems(ctx, res.Structure)
	if err != nil {
		return 0, err
	}
	if err := locate(ctx, res.Pages, forms, owner); err != nil {
		return 0, err
	}
	byPage := map[int]formIndex{}
	for i, f := range forms {
		if f.page >= 0 {
			f.order = i
			if byPage[f.page] == nil {
				byPage[f.page] = formIndex{}
			}
			byPage[f.page].add(f)
		}
	}
	m := typeset.NewMeasurer(ctx)
	t := &takes{pages: res.Pages, owner: owner}
	for _, c := range controls {
		if err := ctx.Err(); err != nil {
			t.finish()
			return 0, err
		}
		if !attach(res, c, byPage, m, t) {
			missed++
		}
	}
	t.finish()
	if err := m.Err(); err != nil {
		return missed, fmt.Errorf("measuring form controls: %w", err)
	}
	return missed, nil
}

// attach makes c a field of its page, its content taken through t, and
// reports whether it did.
func attach(res *layout.Result, c *Control, byPage map[int]formIndex, m *typeset.Measurer, t *takes) bool {
	anchor, ok := res.Anchors[c.ID]
	if !ok || anchor.Page < 1 || anchor.Page > len(res.Pages) {
		return false
	}
	page := anchor.Page - 1
	box, hasBox := res.Extents[c.ID]
	area := typeset.Rect{X: anchor.X - flowSlack, Y: anchor.Y - flowSlack, Width: 2 * flowSlack, Height: flowSlack + maxBaselineDrop}
	if c.Box && hasBox {
		const slack = 1
		area = typeset.Rect{X: box.X - slack, Y: box.Y - slack, Width: box.Width + 2*slack, Height: box.Height + 2*slack}
	}
	best := byPage[page].nearest(area, typeset.Point{X: anchor.X, Y: anchor.Y})
	if best == nil || best.pages != 1 {
		return false
	}
	pg := res.Pages[page]
	taken := t.take(page, best)
	var rect typeset.Rect
	if c.Box && hasBox {
		rect = box
	} else if rect, ok = m.Bounds(taken); !ok || !numeric.Positive(rect.Width) || !numeric.Positive(rect.Height) {
		t.putBack(taken)
		return false
	}
	f := c.Field
	f.Rect, f.Parent = rect, best.elem
	switch f.Kind {
	case typeset.FieldCheckBox, typeset.FieldRadio:
		var other []typeset.Fragment
		if c.Other != nil {
			other = c.Other(taken, rect, m)
		}
		if f.Checked {
			f.Appearance, f.OffAppearance = taken, other
		} else {
			f.Appearance, f.OffAppearance = other, taken
		}
	case typeset.FieldText, typeset.FieldList, typeset.FieldCombo:
		f.Appearance = taken
	}
	pg.Fields = append(pg.Fields, f)
	return true
}

// takes moves the content of Form elements off their pages, a page at a
// time: the first element taken from a page splits the page's content by
// Form element in one walk, and the page loses what its taken elements
// show in one more walk when the controls move to another page or end.
// The page ends as taking each element in turn ([typeset.TakeContent])
// leaves it, at two walks a page instead of one an element.
type takes struct {
	pages []*typeset.Page
	owner map[*typeset.StructElem]*formElem
	// page is the 0-based page being taken from, -1 for none.
	page int
	// split holds the content of each Form element of page.
	split map[*typeset.StructElem][]typeset.Fragment
	// back is the content of the elements put back, in the order they
	// were, to append to page once its taken elements are removed.
	back  []typeset.Fragment
	taken bool
}

// take marks f taken and returns copies of its content on page, without
// a parent, in paint order, as [typeset.TakeContent] returns them.
func (t *takes) take(page int, f *formElem) []typeset.Fragment {
	if t.split == nil || t.page != page {
		t.finish()
		t.page = page
		t.split = typeset.SplitContent(t.pages[page].Content, func(e *typeset.StructElem) *typeset.StructElem {
			if o := t.owner[e]; o != nil {
				return o.elem
			}
			return nil
		})
	}
	f.taken = true
	t.taken = true
	return t.split[f.elem]
}

// putBack puts content taken from the page being taken from back on it,
// after everything else it shows.
func (t *takes) putBack(content []typeset.Fragment) {
	t.back = append(t.back, content...)
}

// finish removes from the page being taken from what its taken elements
// show, appends what was put back and forgets the page.
func (t *takes) finish() {
	if t.split != nil && t.taken {
		pg := t.pages[t.page]
		pg.Content = append(typeset.DropContent(pg.Content, func(e *typeset.StructElem) bool {
			o := t.owner[e]
			return o != nil && o.taken
		}), t.back...)
	}
	t.split, t.back, t.taken = nil, nil, false
}

// formElems returns the Form elements of the tree under root in preorder,
// and the Form element each element under one belongs to. ctx's error
// stops it.
func formElems(ctx context.Context, root *typeset.StructElem) ([]*formElem, map[*typeset.StructElem]*formElem, error) {
	var forms []*formElem
	owner := map[*typeset.StructElem]*formElem{}
	type item struct {
		e    *typeset.StructElem
		form *formElem
	}
	stack := []item{{e: root}}
	for steps := 0; len(stack) > 0; steps++ {
		if steps%walkCheck == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if it.e == nil {
			continue
		}
		form := it.form
		if form == nil && it.e.Role == "Form" {
			form = &formElem{elem: it.e, page: -1}
			forms = append(forms, form)
		}
		if form != nil {
			owner[it.e] = form
		}
		for i := len(it.e.Kids) - 1; i >= 0; i-- {
			stack = append(stack, item{e: it.e.Kids[i], form: form})
		}
	}
	return forms, owner, nil
}

// locate records, for each Form element, the page and origin of its first
// fragment and the pages its content lands on. ctx's error stops it.
func locate(ctx context.Context, pages []*typeset.Page, forms []*formElem, owner map[*typeset.StructElem]*formElem) error {
	if len(forms) == 0 {
		return nil
	}
	steps := 0
	for i, pg := range pages {
		if pg == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		seen := map[*formElem]bool{}
		var walk func(frags []typeset.Fragment, t typeset.Matrix, depth int)
		walk = func(frags []typeset.Fragment, t typeset.Matrix, depth int) {
			for _, fr := range frags {
				steps++
				if steps%walkCheck == 0 && ctx.Err() != nil {
					return
				}
				var parent *typeset.StructElem
				var at typeset.Point
				switch v := fr.(type) {
				case *typeset.Text:
					parent, at = v.Parent, v.Origin
					if len(v.Glyphs) > 0 {
						at.X += v.Glyphs[0].X
						at.Y += v.GlyphY(0)
					}
				case *typeset.Image:
					parent, at = v.Parent, typeset.Point{X: v.Rect.X, Y: v.Rect.Y}
				case *typeset.Path:
					parent = v.Parent
					if len(v.Ops) > 0 {
						at = v.Ops[0].P[0]
					}
				case *typeset.Group:
					if v != nil && depth < limits.MaxGroupDepth {
						g := v.Transform
						if g == (typeset.Matrix{}) {
							g = typeset.Identity
						}
						walk(v.Content, then(g, t), depth+1)
					}
					continue
				}
				// owner holds no nil key: a fragment without a parent has no
				// Form element.
				f := owner[parent]
				if f == nil {
					continue
				}
				if !seen[f] {
					seen[f] = true
					f.pages++
				}
				if f.page < 0 {
					f.page = i
					f.at = typeset.Point{X: float64(t.A*at.X) + float64(t.C*at.Y) + t.E, Y: float64(t.B*at.X) + float64(t.D*at.Y) + t.F}
				}
			}
		}
		walk(pg.Content, typeset.Identity, 0)
	}
	return ctx.Err()
}

// then returns the transform that applies a, then b.
func then(a, b typeset.Matrix) typeset.Matrix {
	return typeset.Matrix{
		A: float64(a.A*b.A) + float64(a.B*b.C),
		B: float64(a.A*b.B) + float64(a.B*b.D),
		C: float64(a.C*b.A) + float64(a.D*b.C),
		D: float64(a.C*b.B) + float64(a.D*b.D),
		E: float64(a.E*b.A) + float64(a.F*b.C) + b.E,
		F: float64(a.E*b.B) + float64(a.F*b.D) + b.F,
	}
}
