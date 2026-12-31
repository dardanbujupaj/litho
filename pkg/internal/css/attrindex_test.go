package css

import (
	"fmt"
	"strings"
	"testing"
)

// TestMatch_AttributeRulesOfOtherAttributesCostNothing tests rules whose
// subject is known by an attribute alone on the elements that have it.
func TestMatch_AttributeRulesOfOtherAttributesCostNothing(t *testing.T) {
	t.Parallel()
	var src strings.Builder
	for i := range 500 {
		fmt.Fprintf(&src, "[data-x%d]{color:red}", i)
	}
	src.WriteString("[data-y][title]{color:red}[TITLE=a]{color:red}")
	got, steps := matchLast(t, src.String(), "<p Data-X3=1 title=a>a")
	if got != 2 {
		t.Errorf("%d declarations match, want 2", got)
	}
	if steps > 2 {
		t.Errorf("%d steps for the 2 rules that name an attribute of the element", steps)
	}
}
