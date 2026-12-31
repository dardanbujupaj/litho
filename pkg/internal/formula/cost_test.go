package formula

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
)

// TestMultiscripts_ReadsItsChildrenAFewTimes finds the prescripts of an
// mmultiscripts of many pairs in reads that follow its children, each of which
// asks where they start.
func TestMultiscripts_ReadsItsChildrenAFewTimes(t *testing.T) {
	st := mathStyle("DejaVu Math TeX Gyre", 10)
	e := el("mmultiscripts", tok("mi", "x"))
	for range 1000 {
		e.Children = append(e.Children, el("mrow"), el("mrow"))
	}
	l := newLayouter(t.Context(), dejavu(t))
	if l.layoutRoot(el("math", e), &st); l.err != nil {
		t.Fatal(l.err)
	}
	if l.looked > 5*len(e.Children) {
		t.Errorf("%d children read %d times", len(e.Children), l.looked)
	}
}

// TestOperatorOf_ReadsItsTextOnce reads the text of an operator once, however
// many elements around it ask what it is.
func TestOperatorOf_ReadsItsTextOnce(t *testing.T) {
	op := attrs(tok("mo", strings.Repeat("a ", 1000)), "stretchy", " TRUE ")
	l := newLayouter(t.Context(), NewSetter(nil, nil))
	if !l.operatorOf(op, infix, nil).stretchy {
		t.Error("the operator does not stretch")
	}
	if n := testing.AllocsPerRun(10, func() { l.operatorOf(op, infix, nil) }); n != 0 {
		t.Errorf("%g allocations to ask again", n)
	}
}

// TestCore_StopsWithTheContext ends the search of a core operator, which walks
// a formula before its layout does, once the context ends.
func TestCore_StopsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	e := tok("mo", "+")
	for range 1000 {
		e = el("mrow", e)
	}
	l := newLayouter(ctx, NewSetter(nil, nil))
	if l.core(e, 0) != nil || !errors.Is(l.err, context.Canceled) {
		t.Errorf("err = %v, want the context's", l.err)
	}
	if l.looked > 600 {
		t.Errorf("%d elements read after the context ended", l.looked)
	}
}

// TestAltText_CostFollowsTheTokens joins tokens read as one word in memory
// that follows their count.
func TestAltText_CostFollowsTheTokens(t *testing.T) {
	allocated := func(n int) uint64 {
		e := el("mrow")
		for range n {
			e.Children = append(e.Children, tok("mi", "abcdefgh"))
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if got := AltTextJoining(e, func(_, _ *Element) bool { return true }); len(got) != 8*n {
			t.Fatalf("%d characters, want %d", len(got), 8*n)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	if a, b := allocated(1000), allocated(8000); b > 16*a {
		t.Errorf("%d bytes for 1,000 tokens, %d for 8,000", a, b)
	}
}
