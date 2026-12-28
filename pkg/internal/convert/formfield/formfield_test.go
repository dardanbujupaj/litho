package formfield

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// mark is a path of the element e at (x, y).
func mark(e *typeset.StructElem, x, y float64) *typeset.Path {
	return &typeset.Path{
		Ops:    []typeset.PathOp{{Kind: typeset.MoveTo, P: [3]typeset.Point{{X: x, Y: y}}}, {Kind: typeset.LineTo, P: [3]typeset.Point{{X: x + 4, Y: y + 4}}}},
		Stroke: &typeset.Stroke{Color: typeset.Black, Width: 1}, Parent: e,
	}
}

func TestAttach(t *testing.T) {
	t.Parallel()
	a, b, c := &typeset.StructElem{Role: "Form"}, &typeset.StructElem{Role: "Form"}, &typeset.StructElem{Role: "Form"}
	p := &typeset.StructElem{Role: "P", Kids: []*typeset.StructElem{a, b, c}}
	root := &typeset.StructElem{Role: "Document", Kids: []*typeset.StructElem{p}}
	border := &typeset.Path{Ops: mark(nil, 10, 10).Ops, Stroke: &typeset.Stroke{Color: typeset.Black, Width: 1}}
	page1 := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{
		border,
		&typeset.Group{Transform: typeset.Matrix{A: 1, D: 1, E: 10, F: 10}, Content: []typeset.Fragment{mark(a, 2, 2)}},
		mark(b, 100, 100),
	}}
	page2 := &typeset.Page{Width: 200, Height: 200, Content: []typeset.Fragment{mark(b, 10, 10), mark(c, 50, 50)}}
	box := typeset.Rect{X: 10, Y: 10, Width: 20, Height: 20}
	res := &layout.Result{
		Pages:     []*typeset.Page{page1, page2},
		Structure: root,
		Anchors: map[string]typeset.Dest{
			NodeID(0): {Page: 1, X: 10, Y: 10},
			NodeID(1): {Page: 1, X: 100, Y: 100},
		},
		Extents: map[string]typeset.Rect{NodeID(0): box, NodeID(1): {X: 100, Y: 100, Width: 10, Height: 10}},
	}
	controls := []*Control{
		{ID: NodeID(0), Box: true, Field: typeset.Field{Kind: typeset.FieldCheckBox, Name: "a", Checked: true}},
		{ID: NodeID(1), Box: true, Field: typeset.Field{Kind: typeset.FieldText, Name: "spans pages"}},
		{ID: NodeID(2), Box: true, Field: typeset.Field{Kind: typeset.FieldText, Name: "never laid out"}},
	}
	if missed, err := Attach(t.Context(), res, controls); err != nil || missed != 2 {
		t.Errorf("Attach missed %d controls (%v), want 2", missed, err)
	}
	if len(page1.Fields) != 1 {
		t.Fatalf("page 1 has %d fields, want 1", len(page1.Fields))
	}
	f := page1.Fields[0]
	if f.Name != "a" || f.Rect != box || f.Parent != a || len(f.Appearance) != 1 || f.OffAppearance != nil {
		t.Errorf("field = %+v", f)
	}
	// The mark moved into the field inside a copy of its group; the
	// border and the other control's content stay.
	if g, ok := f.Appearance[0].(*typeset.Group); !ok || g.Transform.E != 10 || len(g.Content) != 1 {
		t.Errorf("appearance = %+v", f.Appearance)
	}
	if len(page1.Content) != 2 || page1.Content[0] != border {
		t.Errorf("page 1 content = %+v", page1.Content)
	}
	if len(page2.Fields) != 0 || len(page2.Content) != 2 {
		t.Errorf("page 2 changed: %d fields, %d fragments", len(page2.Fields), len(page2.Content))
	}
}

// formPages returns a laid-out result of pages pages, each holding perPage
// check box controls, and the controls in document order.
func formPages(pages, perPage int) (*layout.Result, []*Control) {
	root := &typeset.StructElem{Role: "Document"}
	res := &layout.Result{Structure: root, Anchors: map[string]typeset.Dest{}, Extents: map[string]typeset.Rect{}}
	var controls []*Control
	for p := range pages {
		pg := &typeset.Page{Width: 600, Height: 600}
		for i := range perPage {
			e := &typeset.StructElem{Role: "Form"}
			root.Kids = append(root.Kids, e)
			x, y := float64(i%100*5), float64(i/100*5)
			pg.Content = append(pg.Content, mark(e, x, y))
			id := NodeID(len(controls))
			res.Anchors[id] = typeset.Dest{Page: p + 1, X: x, Y: y}
			res.Extents[id] = typeset.Rect{X: x, Y: y, Width: 4, Height: 4}
			controls = append(controls, &Control{ID: id, Box: true, Field: typeset.Field{Kind: typeset.FieldCheckBox}})
		}
		res.Pages = append(res.Pages, pg)
	}
	return res, controls
}

// TestAttach_ManyControls gives every control its field, on a page and in a
// document of more than any form holds.
func TestAttach_ManyControls(t *testing.T) {
	t.Parallel()
	const perPage = 5_000
	res, controls := formPages(3, perPage)
	missed, err := Attach(t.Context(), res, controls)
	if err != nil || missed != 0 {
		t.Fatalf("Attach missed %d controls (%v)", missed, err)
	}
	for i, pg := range res.Pages {
		if len(pg.Fields) != perPage || len(pg.Content) != 0 {
			t.Errorf("page %d holds %d fields and %d fragments, want %d and none", i+1, len(pg.Fields), len(pg.Content), perPage)
		}
	}
}

// TestAttach_TakesAPageInTwoWalks attaches the controls of a page that
// shows much else: the page is split and rebuilt once, not once a control,
// so the work grows with the page and its controls, not with their
// product.
func TestAttach_TakesAPageInTwoWalks(t *testing.T) {
	const controls, others = 2_000, 20_000
	res, cs := formPages(1, controls)
	pg := res.Pages[0]
	for i := range others {
		pg.Content = append(pg.Content, mark(nil, float64(i%500), 300))
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	missed, err := Attach(t.Context(), res, cs)
	runtime.ReadMemStats(&after)
	if err != nil || missed != 0 || len(pg.Fields) != controls || len(pg.Content) != others {
		t.Fatalf("Attach missed %d (%v): %d fields, %d fragments left", missed, err, len(pg.Fields), len(pg.Content))
	}
	// Taking each control off the whole page allocates a copy of the page
	// a control: 2,000 x 22,000 fragments, about 700 MB.
	if got := after.TotalAlloc - before.TotalAlloc; got > 64<<20 {
		t.Errorf("Attach allocated %d MiB", got>>20)
	}
}

func TestPrinted(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		f    typeset.Field
		want typeset.PrintField
	}{
		{typeset.Field{Kind: typeset.FieldText, Name: "n", Description: "Your name"}, typeset.PrintField{Role: typeset.PrintText, Desc: "Your name"}},
		{typeset.Field{Kind: typeset.FieldCombo, Name: "city"}, typeset.PrintField{Role: typeset.PrintText, Desc: "city"}},
		{typeset.Field{Kind: typeset.FieldList}, typeset.PrintField{Role: typeset.PrintList}},
		{typeset.Field{Kind: typeset.FieldCheckBox, Name: "a", Checked: true}, typeset.PrintField{Role: typeset.PrintCheckBox, Checked: typeset.CheckOn, Desc: "a"}},
		{typeset.Field{Kind: typeset.FieldRadio, Name: "c"}, typeset.PrintField{Role: typeset.PrintRadio, Checked: typeset.CheckOff, Desc: "c"}},
	} {
		if got := Printed(&tc.f); got != tc.want {
			t.Errorf("Printed(%+v) = %+v, want %+v", tc.f, got, tc.want)
		}
	}
}

// TestAttach_StopsOnCancel checks that a cancelled context stops the walks
// over the structure tree and the pages before they visit them whole.
func TestAttach_StopsOnCancel(t *testing.T) {
	t.Parallel()
	const n = 200_000
	root := &typeset.StructElem{Role: "Document"}
	page := &typeset.Page{Width: 200, Height: 200}
	for range n {
		e := &typeset.StructElem{Role: "Form"}
		root.Kids = append(root.Kids, e)
		page.Content = append(page.Content, mark(e, 10, 10))
	}
	res := &layout.Result{Pages: []*typeset.Page{page}, Structure: root}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Attach(ctx, res, []*Control{{ID: NodeID(0)}}); !errors.Is(err, context.Canceled) {
		t.Errorf("Attach on a cancelled context = %v, want context.Canceled", err)
	}
	if err := locate(ctx, res.Pages, []*formElem{{elem: root.Kids[0], page: -1}}, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("locate on a cancelled context = %v, want context.Canceled", err)
	}
}
