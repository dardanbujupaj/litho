package docx

import (
	"errors"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// errSharedStyleWritten reports a style written after it was shared: a
// converter bug.
var errSharedStyleWritten = errors.New("a node's style was written after it was shared")

// isMalformed reports an error of a part that does not parse.
func isMalformed(err error) bool { return errors.Is(err, office.ErrMalformed) }
