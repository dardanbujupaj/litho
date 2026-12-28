package formula

import (
	"context"
	"reflect"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestStyle_EqualReadsEveryField tells apart two styles that differ in any
// one field, so that a [Measurer] never takes a box laid out in another.
func TestStyle_EqualReadsEveryField(t *testing.T) {
	t.Parallel()
	typ := reflect.TypeFor[Style]()
	for i := range typ.NumField() {
		a, b := Style{}, Style{}
		if !setField(reflect.ValueOf(&b).Elem().Field(i)) {
			t.Fatalf("no value to give %s of type %s", typ.Field(i).Name, typ.Field(i).Type)
		}
		if a.equal(&b) || !b.equal(&b) {
			t.Errorf("a style that differs in %s passes for the same", typ.Field(i).Name)
		}
	}
}

// setField gives v a value other than its zero one.
func setField(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.String:
		v.SetString("x")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.Array:
		return setField(v.Index(v.Len() - 1))
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
	case reflect.Struct:
		return setField(v.Field(0))
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
	case reflect.Func:
		v.Set(reflect.MakeFunc(v.Type(), nil))
	default:
		return false
	}
	return true
}

// TestMeasurer_KeepsThePartsItMeasured lays out each of the elements nested in
// one another once however many of them are measured, at the size a whole
// layout gives, and gives back what it held.
func TestMeasurer_KeepsThePartsItMeasured(t *testing.T) {
	s := dejavu(t)
	st := mathStyle("DejaVu Math TeX Gyre", 10)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	m := s.Measurer(ctx)
	const depth = 200
	e := el("mrow", tok("mi", "x"))
	boxes, laid := 0, 0
	for i := range depth {
		e = el("mrow", tok("mo", "("), e, tok("mo", ")"))
		b, err := m.Measure(e, st)
		if err != nil {
			t.Fatal(err)
		}
		if i == depth/2 {
			boxes, laid = m.l.charged, m.l.elements
		}
		if i == depth-1 {
			if want := lay(t, s, el("math", e), st); !near(b.Width, want.Width) || !near(b.Ascent, want.Ascent) {
				t.Errorf("measured %v by %v, want %v by %v", b.Width, b.Ascent, want.Width, want.Ascent)
			}
		}
	}
	if got := m.l.elements; got > 5*laid/2 {
		t.Errorf("%d elements laid out for %d levels, %d for half of them", got, depth, laid)
	}
	if got := m.l.charged; got > 5*boxes/2 {
		t.Errorf("%d boxes kept for %d levels, %d for half of them", got, depth, boxes)
	}
	before, kept := mem.Held(), int64(m.l.charged)*boxCost+int64(len(m.l.boxes))*measuredCost
	m.Close()
	if got := before - mem.Held(); got != kept || kept == 0 {
		t.Errorf("%d bytes given back, want the %d of the boxes", got, kept)
	}
}

// TestMeasurer_ForgetsWhatItReplaces keeps the last box of each part alone
// when the parts around it set it in another size each time.
func TestMeasurer_ForgetsWhatItReplaces(t *testing.T) {
	s := dejavu(t)
	m := s.Measurer(context.Background())
	e := el("mrow", tok("mi", "x"))
	elements := 3
	for range 50 {
		e = el("mrow", tok("mo", "("), el("msup", tok("mi", "y"), e), tok("mo", ")"))
		elements += 5
		if _, err := m.Measure(e, mathStyle("DejaVu Math TeX Gyre", 10)); err != nil {
			t.Fatal(err)
		}
		if m.l.charged > elements || m.l.charged != m.l.kept || len(m.l.boxes) > elements {
			t.Fatalf("%d boxes held in %d parts for %d elements", m.l.charged, len(m.l.boxes), elements)
		}
	}
}
