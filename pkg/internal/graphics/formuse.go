package graphics

import (
	"math"

	"github.com/gotenberg/litho/pkg/internal/graphics/content"
)

// FormMarks is what the content of a form XObject, and of the forms it draws,
// holds that a machine may record or that outlives the form.
type FormMarks uint8

// The marks of a form.
const (
	// FormShowsText is an operator that shows text.
	FormShowsText FormMarks = 1 << iota
	// FormPaintsImages is an image, or a Do whose XObject does not read or is
	// a form that does not: what [Machine.RecordImageBoxes] accounts for.
	FormPaintsImages
	// FormPaintsPaths is a painted path.
	FormPaintsPaths
	// FormPaintsShadings is a shading operator.
	FormPaintsShadings
	// FormHoldsUnknown is an operator the machine has no handler for.
	FormHoldsUnknown
	// FormAlwaysRuns is content whose effect only running it tells: a q or Q
	// without its pair, which reaches the graphics state of the caller, a
	// glyph metric, a form that draws itself, or one that takes the XObjects
	// it draws from its caller's resources.
	FormAlwaysRuns
)

// maxFormChunks bounds [FormUse.Chunks]: the sum over forms that draw each
// other grows as a power of their number. It fits an int of 32 bits twice, and
// no page a reader can wait for starts as many chunks.
const maxFormChunks = math.MaxInt32 / 2

// FormUse is what drawing a form XObject does to a machine, known without
// running it: a form that marks nothing the machine reads
// ([Machine.ReadsForm]) is not run again for each Do that draws it.
type FormUse struct {
	Marks FormMarks
	// Height counts the forms of the longest chain the form draws, itself
	// included.
	Height int
	// Chunks is how far one drawing of the form advances [Machine.Chunk].
	Chunks int
}

// Draw adds to u the drawing of a form of use inner.
func (u *FormUse) Draw(inner FormUse) {
	u.Marks |= inner.Marks
	u.Height = max(u.Height, inner.Height+1)
	u.Chunks = min(u.Chunks+inner.Chunks, maxFormChunks)
}

// Run adds to u what op does, an operator other than Do, q and Q.
func (u *FormUse) Run(op content.Operation) {
	switch op.Operator {
	case "Tj", "TJ":
		u.Marks |= FormShowsText | FormHoldsUnknown
		return
	case "'", "\"":
		u.Marks |= FormShowsText
	case "BI":
		u.Marks |= FormPaintsImages
	case "sh":
		u.Marks |= FormPaintsShadings | FormHoldsUnknown
		return
	case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*":
		u.Marks |= FormPaintsPaths
	case "d0", "d1":
		u.Marks |= FormAlwaysRuns
	default:
		if _, ok := opHandlers[op.Operator]; !ok {
			u.Marks |= FormHoldsUnknown
			return
		}
	}
	if startsChunk(op) {
		u.Chunks = min(u.Chunks+1, maxFormChunks)
	}
}

// startsChunk reports whether the handler of op advances [Machine.Chunk].
func startsChunk(op content.Operation) bool {
	switch op.Operator {
	case "BT", "ET", "T*", "'":
		return true
	case "Td", "TD", "Tf":
		return len(op.Operands) == 2
	case "\"":
		return len(op.Operands) == 3
	case "Tm":
		return len(op.Operands) == 6
	}
	return false
}

// ReadsForm reports whether the machine, whose current content sits depth forms
// below the page, has to run a form of use u: the form holds something the
// machine records or its caller extracts, or nests past maxDepth, which the
// caller answers for.
func (m *Machine) ReadsForm(u FormUse, depth, maxDepth int) bool {
	reads := FormAlwaysRuns
	if !m.IgnoreTextOps {
		reads |= FormShowsText
	}
	if m.RecordImageBoxes {
		reads |= FormPaintsImages
	}
	if m.RecordPathBoxes {
		reads |= FormPaintsPaths
	}
	if m.RecordShadingBoxes {
		reads |= FormPaintsShadings
	}
	if m.RecordUnknownOperators {
		reads |= FormHoldsUnknown
	}
	return u.Marks&reads != 0 || depth+u.Height > maxDepth
}
