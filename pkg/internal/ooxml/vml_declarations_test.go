package ooxml

import (
	"fmt"
	"strings"
	"testing"
)

// TestParseVMLStyle_ManyUnknownNames reads a width behind more names VML does
// not have than a style keeps: the width stands, and the names are capped.
func TestParseVMLStyle_ManyUnknownNames(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for i := range 2 * maxVMLDeclarations {
		fmt.Fprintf(&b, "x%d:1;", i)
	}
	b.WriteString("width:12pt")
	st := ParseVMLStyle(b.String())
	if w, ok := st.Length("width", 1); !ok || w != 12 {
		t.Errorf("width %v, %v; want 12 points", w, ok)
	}
	if len(st) != maxVMLDeclarations+1 {
		t.Errorf("%d names kept, want %d and the width", len(st), maxVMLDeclarations)
	}
}
