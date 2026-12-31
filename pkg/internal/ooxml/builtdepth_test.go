package ooxml

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// TestAddTree_DepthOfAParse adds trees as deep as a parse reads and one level
// deeper: both take the first and refuse the second.
func TestAddTree_DepthOfAParse(t *testing.T) {
	t.Parallel()
	for _, depth := range []int{limits.DefaultMaxConvertDepth, limits.DefaultMaxConvertDepth + 1} {
		_, parse := Parse(t.Context(), []byte(strings.Repeat("<a>", depth)+strings.Repeat("</a>", depth)), nil)
		root := &Element{Local: "a"}
		for e, i := root, 1; i < depth; i++ {
			kid := &Element{Local: "a"}
			e.Children, e = []*Element{kid}, kid
		}
		add := NewPackage(nil).AddTree("a", root, office.TreeHold{})
		if (parse == nil) != (add == nil) || (add == nil) != (depth == limits.DefaultMaxConvertDepth) {
			t.Errorf("%d elements deep: a parse gives %v, AddTree %v", depth, parse, add)
		}
	}
}
