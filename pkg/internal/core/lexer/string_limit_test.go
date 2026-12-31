package lexer

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ioat"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// TestStringLimit asserts that a lexer reads a string of any length unless
// WithStringLimit bounds it, and that a longer string then fails with the
// limit that refuses it, whether the string is closed or runs to the end.
func TestStringLimit(t *testing.T) {
	t.Parallel()

	text := strings.Repeat("41", 6<<20)
	for _, tc := range []struct {
		src  string
		want TokenType
	}{
		{"(" + text + ")", TokenString},
		{"<" + text + ">", TokenHexString},
	} {
		tok, err := NewLexer(ioat.NewBytesReader([]byte(tc.src), 0)).NextToken()
		if err != nil || tok.Type != tc.want || len(tok.Value) != len(tc.src) {
			t.Errorf("no limit: NextToken = a %v of %d bytes, %v; want a %v of %d", tok.Type, len(tok.Value), err, tc.want, len(tc.src))
		}
		for _, limit := range []int{0, len("(ABCDEF)")} {
			short := tc.src[:1] + "ABCDEF" + tc.src[len(tc.src)-1:]
			if _, err := NewLexer(ioat.NewBytesReader([]byte(short), 0)).WithStringLimit(int64(limit)).NextToken(); err != nil {
				t.Errorf("limit %d: %q fails with %v", limit, short, err)
			}
		}
		for _, src := range []string{tc.src, tc.src[:len(tc.src)-1]} {
			_, err := NewLexer(ioat.NewBytesReader([]byte(src), 0)).WithStringLimit(1024).NextToken()
			if !errors.Is(err, limits.ErrObjectTooLarge) || limits.Field(err) != "MaxStreamBytes" {
				t.Errorf("limit 1024: NextToken fails with %v; want ErrObjectTooLarge, which MaxStreamBytes raises", err)
			}
		}
	}
}
