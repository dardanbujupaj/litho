package svg

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestParse_Depth draws elements nested to the depth a conversion follows,
// past the 512 of the HTML parser, and refuses deeper ones, those a use
// element instantiates included.
func TestParse_Depth(t *testing.T) {
	t.Parallel()
	groups := func(n int, inner string) string {
		return strings.Repeat("<g>", n) + inner + strings.Repeat("</g>", n)
	}
	const head = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="10" height="10"><title>a &eacute;</title>`
	const rect = `<rect width="10" height="10"/>`
	const limit = limits.DefaultMaxConvertDepth
	for _, tc := range []struct {
		name, src string
		refused   bool
	}{
		{"at the limit", head + groups(limit-2, rect) + "</svg>", false},
		{"past the limit", head + groups(limit-1, rect) + "</svg>", true},
		{"in the definitions", head + "<defs>" + groups(limit-1, rect) + "</defs></svg>", true},
		{"used within the limit", head + `<defs><g id="d">` + groups(limit/2-10, rect) + "</g></defs>" + groups(limit/2-10, `<use xlink:href="#d"/>`) + "</svg>", false},
		{"used past the limit", head + `<defs><g id="d">` + groups(limit/2+10, rect) + "</g></defs>" + groups(limit/2+10, `<use xlink:href="#d"/>`) + "</svg>", true},
	} {
		doc, err := Parse(context.Background(), []byte(tc.src), Options{})
		if tc.refused {
			if limits.Field(err) != "MaxConvertDepth" || !errors.Is(err, limits.ErrInputTooLarge) {
				t.Errorf("%s: %v, want MaxConvertDepth", tc.name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if frags := doc.Draw(context.Background(), typeset.Rect{Width: 10, Height: 10}); len(frags) == 0 || len(doc.Warnings()) != 0 {
			t.Errorf("%s: %d fragments, warnings %+v", tc.name, len(frags), doc.Warnings())
		}
	}
}
