package typeset

import (
	"bytes"
	"context"
	"errors"
	"math"
	"regexp"
	"testing"
)

// lateRect returns a Late that draws a red square of side 10 at (x, x), and one
// that draws nothing for a negative x.
func lateRect(x float64) func(context.Context) ([]Fragment, error) {
	return func(context.Context) ([]Fragment, error) {
		if x < 0 {
			return nil, nil
		}
		return []Fragment{rectPath(Rect{X: x, Y: x, Width: 10, Height: 10}, &Fill{Color: Color{R: 1, A: 1}})}, nil
	}
}

// lateFile writes a page showing under a group what l draws, set before the
// page is written or after.
func lateFile(t *testing.T, draw func(context.Context) ([]Fragment, error), before bool) ([]byte, error) {
	t.Helper()
	s, err := newStream(t.Context(), Options{}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	l := &Late{}
	if before {
		l.Draw = draw
	}
	root := &StructElem{Role: "Document"}
	pg := &Page{Width: 100, Height: 100, Content: []Fragment{&Group{Transform: Matrix{A: 2, D: 2, E: 5, F: 5}, Opacity: 0.5, Content: []Fragment{&Group{Late: l}}}}}
	if err := s.Page(t.Context(), pg); err != nil {
		return nil, err
	}
	l.Draw = draw
	var out bytes.Buffer
	err = s.Close(t.Context(), &Document{Structure: root}, &out)
	return out.Bytes(), err
}

func TestLate(t *testing.T) {
	failed := errors.New("no")
	for _, tc := range []struct {
		scenario string
		draw     func(context.Context) ([]Fragment, error)
		before   bool
		want     error
		box      string
	}{
		{"known once the page is written", lateRect(10), false, nil, "[9 9 21 21]"},
		{"known before it", lateRect(10), true, nil, ""},
		{"with nothing to show", lateRect(-1), false, nil, "[0 0 0 0]"},
		{"off the page", lateRect(500), false, nil, "[0 0 0 0]"},
		{"never known", nil, false, ErrInvalidGroup, ""},
		{"that fails", func(context.Context) ([]Fragment, error) { return nil, failed }, false, failed, ""},
		{"that is not valid", lateRect(math.Inf(1)), false, ErrInvalidPath, ""},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			out, err := lateFile(t, tc.draw, tc.before)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			box := regexp.MustCompile(`/BBox ?(\[[^]]*\])`).FindSubmatch(out)
			if tc.want == nil && (tc.box == "") != (box == nil) || box != nil && string(box[1]) != tc.box {
				t.Errorf("form box %q, want %q", box, tc.box)
			}
		})
	}
}
