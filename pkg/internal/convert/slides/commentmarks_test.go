package slides

import (
	"math"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestCommentMarks_PlaceThatIsNoNumber checks that a comment whose place is no
// number is written at the corner of its slide.
func TestCommentMarks_PlaceThatIsNoNumber(t *testing.T) {
	t.Parallel()
	b := &builder{doc: &Document{Width: 100, Height: 80}, warned: map[string]bool{}}
	c := &typeset.Comment{Text: "x"}
	marks := b.commentMarks(&Slide{Comments: []Comment{
		{Comment: c, At: typeset.Rect{X: math.NaN(), Y: math.NaN(), Width: 10, Height: 10}},
		{Comment: c, At: typeset.Rect{X: math.Inf(1), Y: 5, Width: 10, Height: 10}},
	}}, typeset.Identity, &typeset.StructElem{})
	if len(marks) != 2 || marks[0].At != (typeset.Rect{Width: 10, Height: 10}) || marks[1].At != (typeset.Rect{X: 90, Y: 5, Width: 10, Height: 10}) {
		t.Errorf("marks %+v, want one at the corner and one at the right edge", marks)
	}
	if b.commentMarks(&Slide{Comments: []Comment{{Comment: c}}}, typeset.Identity, &typeset.StructElem{}); len(b.warnings) != 1 {
		t.Errorf("warnings %+v, want the comment without a size", b.warnings)
	}
}
