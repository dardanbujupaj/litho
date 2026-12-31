package typeset

import (
	"bytes"
	"testing"
)

// TestLate_InATransparencyGroup checks a transparency group that holds only
// content a later page decides is written: nothing of it can be measured as
// its page is written, and it is painted all the same.
func TestLate_InATransparencyGroup(t *testing.T) {
	t.Parallel()
	s, err := newStream(t.Context(), Options{}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Abort()
	l := &Late{}
	pg := &Page{Width: 100, Height: 100, Content: []Fragment{&Group{Opacity: 0.5, Transparency: &TransparencyGroup{}, Content: []Fragment{&Group{Late: l}}}}}
	if err := s.Page(t.Context(), pg); err != nil {
		t.Fatal(err)
	}
	l.Draw = lateRect(10)
	var out bytes.Buffer
	if err := s.Close(t.Context(), &Document{Structure: &StructElem{Role: "Document"}}, &out); err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(out.Bytes(), []byte("/BBox")); n != 2 {
		t.Errorf("%d form XObjects, want the group's and the one of its late content", n)
	}
}
