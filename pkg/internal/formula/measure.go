package formula

import (
	"context"
	"fmt"
	"slices"
	"unsafe"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// Measurer measures parts of one formula that hold one another: an element
// it has laid out keeps its box, so the parts around it cost what they add.
// An element must not change once a part that holds it is measured.
//
// A Measurer is not safe for concurrent use, and it lays out with its
// [Setter], which is not either.
type Measurer struct{ l *layouter }

// measuredBox is the box of an element laid out in style st under c, own the
// boxes in it that no other measuredBox counts.
type measuredBox struct {
	st  *Style
	c   lctx
	box *box
	own int
}

// measuredCost is what a kept box holds beside [boxCost]: the style it was
// laid out in and its entry.
const measuredCost = int64(unsafe.Sizeof(Style{})+unsafe.Sizeof(measuredBox{})) + 64

// Measurer returns a measurer of the parts of one formula, whose boxes count
// against ctx's memory budget until [Measurer.Close].
func (s *Setter) Measurer(ctx context.Context) *Measurer {
	return &Measurer{l: &layouter{ctx: ctx, s: s, mem: limits.BudgetFrom(ctx), boxes: map[*Element]measuredBox{}}}
}

// Measure lays root out as [Setter.Layout] does and returns its size alone: a
// box that draws nothing.
func (m *Measurer) Measure(root *Element, st Style) (*Box, error) {
	if root.Style != nil {
		st = *root.Style
	}
	if st.Size <= 0 {
		return nil, fmt.Errorf("measuring a formula at size %g: %w", st.Size, errInvalidStyle)
	}
	b := m.l.layoutRoot(root, &st)
	// No part holds the root, and the boxes that no part keeps end here.
	m.l.drop(root)
	m.l.mem.Release(int64(m.l.charged-m.l.kept) * boxCost)
	m.l.charged = m.l.kept
	if m.l.err != nil {
		return nil, m.l.err
	}
	return &Box{Width: b.w, Ascent: b.asc, Descent: b.desc}, nil
}

// Close gives back what the boxes held of the memory budget.
func (m *Measurer) Close() {
	m.l.mem.Release(int64(m.l.charged)*boxCost + int64(len(m.l.boxes))*measuredCost)
	m.l.boxes, m.l.charged, m.l.kept = nil, 0, 0
}

// measured returns the kept box of e laid out in st under c, nil for none.
func (l *layouter) measured(e *Element, st *Style, c lctx) *box {
	if k, ok := l.boxes[e]; ok && k.c == c && k.st.equal(st) {
		return k.box
	}
	return nil
}

// keep records the box b of e, for a [Measurer].
func (l *layouter) keep(e *Element, b measuredBox) {
	if l.boxes == nil || l.err != nil || isToken(e.Name) {
		return
	}
	l.drop(e)
	if err := l.mem.Charge(measuredCost, "formula boxes"); err != nil {
		l.fail(err)
		return
	}
	l.boxes[e] = b
	l.kept += b.own
}

// drop gives back the kept box of e.
func (l *layouter) drop(e *Element) {
	old, ok := l.boxes[e]
	if !ok {
		return
	}
	delete(l.boxes, e)
	l.kept -= old.own
	l.charged -= old.own
	l.mem.Release(measuredCost + int64(old.own)*boxCost)
}

// equal reports whether st lays an element out as o does.
func (st *Style) equal(o *Style) bool {
	if st == o {
		return true
	}
	return st.sameText(o) && st.sameBox(o)
}

// sameText reports whether st and o set the text and the script levels of an
// element alike.
func (st *Style) sameText(o *Style) bool {
	return st.Size == o.Size && st.Weight == o.Weight && st.Italic == o.Italic && st.Lang == o.Lang &&
		st.Fallback == o.Fallback && st.Color == o.Color && st.Display == o.Display && st.Cramped == o.Cramped &&
		st.Depth == o.Depth && st.MathAuto == o.MathAuto && st.FontVariants == o.FontVariants &&
		st.ScriptScale == o.ScriptScale && st.Hidden == o.Hidden && st.RTL == o.RTL &&
		st.ScriptKerning == o.ScriptKerning && st.Distances == o.Distances && st.Enclose == o.Enclose &&
		slices.Equal(st.Families, o.Families) && slices.Equal(st.OperatorFamilies, o.OperatorFamilies)
}

// sameBox reports whether st and o size and paint the box of an element
// alike.
func (st *Style) sameBox(o *Style) bool {
	return st.Background == o.Background && st.Padding == o.Padding && st.Border == o.Border &&
		st.Margin == o.Margin && st.BorderColor == o.BorderColor && st.Width == o.Width &&
		st.Height == o.Height && st.HasWidth == o.HasWidth && st.HasHeight == o.HasHeight
}
