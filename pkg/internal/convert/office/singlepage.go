package office

import (
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// LayoutPages returns the most pages a document may be laid out on when
// maxPages are the most its PDF may have, 0 for the default. A document
// written as a single page prints one: what flows past the tallest one is laid
// out on more, which do not count: the conversion then fails
// ([SinglePageTooLarge]).
func LayoutPages(maxPages int, single bool) int {
	if single {
		return max(maxPages, limits.DefaultMaxConvertPages)
	}
	return maxPages
}

// SinglePageTooLarge returns the error of a single page whose content passes
// limit, the longest side a page has in a file of the version asked for: no
// setting raises it, and nothing past it would print.
func SinglePageTooLarge(limit float64) error {
	return fmt.Errorf("%w: the content of a single page is longer than %.0f points, the longest page", limits.ErrInputTooLarge, limit)
}
