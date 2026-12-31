package jpx

import (
	"errors"
	"fmt"
)

// Sentinel errors for JPEG 2000 decoding failures.
var (
	// ErrMalformed indicates data that breaks a rule of ITU-T T.800, or a
	// list of channels that is empty or names a component or palette column
	// the image lacks.
	ErrMalformed = errors.New("malformed JPEG 2000 data")

	// ErrUnsupported indicates data this decoder does not decode: a
	// capability beyond ITU-T T.800, or a depth or size past what it holds.
	ErrUnsupported = errors.New("unsupported JPEG 2000 construct")

	// ErrPartial indicates samples that lack coded data, which
	// [Image.RenderChecked] returns alongside it: a tile whose data ends before
	// its last packet, a tile no tile-part carries, or a code-block whose
	// segmentation symbols show its data is corrupt.
	ErrPartial = errors.New("JPEG 2000 tiles lack some of their coded data")

	// ErrLimit indicates data that exceeds one of this package's anti-DoS
	// limits.
	ErrLimit = errors.New("JPEG 2000 data exceeds a decoding limit")

	// ErrTooLarge indicates an image past what the caller's cap admits: of more
	// samples than it, on the grid it renders on too, or of more precincts and
	// code-blocks than follow from it. A larger cap decodes it. It wraps
	// [ErrLimit].
	ErrTooLarge = fmt.Errorf("%w: too large", ErrLimit)
)
