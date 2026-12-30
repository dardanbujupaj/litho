package function

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// Sentinel errors for PDF function evaluation.
var (
	// ErrUnsupportedType indicates a /FunctionType that ISO 32000-1, 7.10
	// does not define. Types 0, 2, 3 and 4 are all evaluated.
	ErrUnsupportedType = errors.New("function: unsupported /FunctionType")

	// ErrMalformed indicates a function object whose entries are missing, of
	// the wrong type, out of range or mutually inconsistent, or a type 4
	// program that leaves fewer values than /Range declares.
	ErrMalformed = errors.New("function: malformed function object")

	// ErrInputCount indicates an evaluation whose input count does not match
	// the function's /Domain.
	ErrInputCount = errors.New("function: wrong number of inputs")

	// ErrStitchTooLarge indicates a type 3 function whose subfunctions nest
	// deeper than the anti-DoS bound of [New] allows.
	ErrStitchTooLarge = errors.New("function: stitching function too large")

	// ErrTooLarge indicates a function that takes more memory or work than the
	// stream budget admits. It wraps [limits.ErrStreamTooLarge].
	ErrTooLarge = fmt.Errorf("function: too large: %w", limits.ErrStreamTooLarge)

	// ErrStitchCycle indicates a type 3 function that names itself, directly
	// or through its subfunctions, so it describes no finite function.
	ErrStitchCycle = errors.New("function: stitching function names itself")
)
