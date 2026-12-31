package typography

import (
	"context"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// drawnInPlace is what drawing a form does beside its content, written as a page
// that draws the content without a form writes it: the state saved, the /Matrix
// and the /BBox applied, the state restored (ISO 32000-1, 8.10.1). [chargeForm]
// counts it at each drawing, so forms of a few bytes count for the work they are.
const drawnInPlace = "q 1 0 0 1 0 0 cm 0 0 1 1 re W n Q\n"

// chargeForm counts one more drawing of a form of size bytes of content among
// what the page draws, and refuses it once the page would hold more content than
// it may ([limits.MaxPageContentBytes]) had it written in place what each Do
// draws. Without it a file of a few kilobytes whose forms draw each other
// several times asks for a walk, and for text, that grow as a power of its
// forms.
//
// The bound is that of the page's own content, since it means the same work: a
// page that draws a form a thousand times has as many operators to run, and
// shows as many glyphs, as one that writes the form's content a thousand times.
// The two are counted apart, so a page of the most content still draws forms.
func chargeForm(ctx context.Context, doc *document.Document, machine *graphics.Machine, size int64) error {
	machine.FormContent += size + int64(len(drawnInPlace))
	limit := limits.MaxPageContentBytes(doc.Limits())
	if machine.FormContent <= limit {
		return nil
	}
	err := fmt.Errorf("%w of %d bytes", limits.ErrFormContentTooLarge, limit)
	// An annotation's appearance that does not read is passed over, and this
	// one is sound.
	limits.Refused(ctx, err)
	return err
}
