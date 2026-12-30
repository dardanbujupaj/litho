package treewalk

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// TestWalk_Order pins that a visit's items are walked before the ones left
// beside it, in the order pushed, and that an item pushed after a subtree is
// reached once the subtree is done.
func TestWalk_Order(t *testing.T) {
	t.Parallel()
	kids := map[string][]string{"a": {"b", "c", "end a"}, "b": {"d", "end b"}, "e": {"f"}}
	var got []string
	done := Walk(context.Background(), func(s *Stack[string], item string) bool {
		got = append(got, item)
		s.Push(kids[item]...)
		return true
	}, "a", "e")
	want := []string{"a", "b", "d", "end b", "c", "end a", "e", "f"}
	if !done || !slices.Equal(got, want) {
		t.Errorf("Walk = %v, %v, want %v, true", got, done, want)
	}
}

func TestWalk_Stops(t *testing.T) {
	t.Parallel()
	n := 0
	endless := func(s *Stack[int], item int) bool {
		n++
		s.Push(item + 1)
		return item < 5
	}
	if Walk(context.Background(), endless, 1) || n != 5 {
		t.Errorf("Walk did not stop at the visit that returned false: %d visits", n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if Walk(ctx, func(*Stack[int], int) bool { return true }, 1) {
		t.Error("Walk went on under a done context")
	}
}

func TestPath_String(t *testing.T) {
	t.Parallel()
	p := Root("root").IndexKey(0, "/", "Sect").IndexKey(-1, "/", "P").Key(" ", "/Next").Index(2)
	if got, want := p.String(), "root[0]/Sect/P /Next[2]"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if got := (*Path)(nil).String(); got != "" {
		t.Errorf("nil path = %q", got)
	}

	p = Root("root")
	whole := "root"
	for range 2*pathEnds - 1 {
		p = p.IndexKey(1, "/", "Div")
		whole += "[1]/Div"
	}
	if got := p.String(); got != whole {
		t.Errorf("a path of %d steps is not whole: %q", 2*pathEnds, got)
	}
	for range 100_000 {
		p = p.IndexKey(1, "/", "Div")
	}
	p = p.IndexKey(3, "/", "P")
	want := "root" + strings.Repeat("[1]/Div", pathEnds-1) + "..." + strings.Repeat("[1]/Div", pathEnds-1) + "[3]/P"
	if got := p.String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
