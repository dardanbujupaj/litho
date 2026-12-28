package pptx

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// errNotPresentationPart reports a part whose root is not the
// PresentationML element its relationship promises.
var errNotPresentationPart = fmt.Errorf("%w: not the expected PresentationML part", office.ErrMalformed)
