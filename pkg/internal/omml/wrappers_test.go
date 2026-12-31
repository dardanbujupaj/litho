package omml

import (
	"strings"
	"testing"
)

// TestReadRunsInWrappers reads the runs an equation holds inside a
// WordprocessingML element: none is left out.
func TestReadRunsInWrappers(t *testing.T) {
	t.Parallel()
	const run = `<m:r><m:t>7</m:t></m:r>`
	for _, w := range []string{"w:fldSimple", "w:dir", "w:bdo", "w:ins", "w:hyperlink", "m:oMath"} {
		q := read(t, `<m:r><m:t>1+</m:t></m:r><`+w+`>`+run+`</`+w+`>`)
		if got := q.AltText(); !strings.Contains(got, "7") {
			t.Errorf("%s: the equation reads %q, want its 7", w, got)
		}
	}
}
