package formfield

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestStyledLine_KeepsEveryLine lays a value of several lines out on one.
func TestStyledLine_KeepsEveryLine(t *testing.T) {
	t.Parallel()
	fonts, err := text.NewFonts(t.Context(), nil, []string{filepath.Join("..", "..", "layout", "testdata")})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ in, want string }{
		{"one", "one"}, {"one\ntwo\r\nthree\u2028four\v\u0085\u2029", "onetwothreefour"}, {"\n", ""}, {"", ""},
	} {
		l, ok := oneLine(t.Context(), fonts, tc.in, "Ahem", 10, typeset.Black)
		var got strings.Builder
		for _, r := range l.Runs {
			for g := range r.Glyphs {
				got.WriteString(r.GlyphText(g))
			}
		}
		if got.String() != tc.want || ok != (tc.want != "") {
			t.Errorf("%q: %q, %v, want %q", tc.in, got.String(), ok, tc.want)
		}
	}
}
