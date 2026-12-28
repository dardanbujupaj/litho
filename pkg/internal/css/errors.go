package css

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// ErrTooComplex reports a document and stylesheets whose cascade asks for
// more work than one Compute call allows. It wraps limits.ErrInputTooLarge.
var ErrTooComplex = fmt.Errorf("%w: cascade too complex", limits.ErrInputTooLarge)
