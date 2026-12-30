package page

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/filter"
	"github.com/gotenberg/litho/pkg/internal/limits"
)

// ErrTooLarge reports a render past a budget: a page whose pixels at the
// requested resolution exceed the render pixel budget, the clips one render
// keeps past their share of it, content that takes more work than one render
// does ([maxRenderOperators]) or nests past [maxNesting], or content a budget
// of [models.Limits] cannot draw, which [limits.Field] then names. pkg/pdf
// re-exports it as pdf.ErrRenderTooLarge.
var ErrTooLarge = errors.New("page render exceeds its budget")

// ErrTooMuchWork reports content that takes more work than one render does
// ([maxRenderOperators]). It wraps [ErrTooLarge], and [limits.Field] names
// MaxRenderPixels for it, but fewer pixels are no way around it: the operators
// of the content count at any resolution.
var ErrTooMuchWork = fmt.Errorf("%w: its content takes too much work", ErrTooLarge)

// ErrStopped reports a render [Options.StopOverBudget] or
// [Options.StopCoarseMasks] ended early. It wraps [ErrTooLarge], so every
// construct that stops on a budget stops on it too.
var ErrStopped = fmt.Errorf("%w: render stopped where the caller asked", ErrTooLarge)

// ErrInvalidOptions reports options a render cannot draw with: a resolution
// that is not positive and finite, a CMYK device profile that is not one
// ([Options.CMYKProfile]), or an [Options.Window] or [Options.Within] that
// does not fit the page. pkg/pdf re-exports it as pdf.ErrInvalidRenderOptions.
var ErrInvalidOptions = errors.New("invalid render options")

// pastRenderPixels returns the error of a raster past the render pixel budget,
// which [models.Limits.MaxRenderPixels] raises.
func pastRenderPixels(err error) error {
	return pastLimit("MaxRenderPixels", err)
}

// maxNesting is how many forms, tiling patterns and Type 3 glyphs deep a render
// draws. Anti-DoS guard, not spec-mandated: ISO 32000-1 puts no limit on
// nesting, and each level holds the interpreter's frames on the stack, which
// this alone protects. The work of nested content is bounded by
// [maxRenderOperators], whatever its depth.
//
// It is not [models.Limits.MaxFormDepth], which says how deep the readers of a
// document look and keeps to far fewer levels: a page draws whole at the
// default limits.
//
// # Corpus evidence
//
//   - verapdf PDF_A-1b__veraPDF_test_suite_6-1-12-t08-pass-c.pdf: a conforming
//     file of 33 nested forms, whose innermost form paints a rectangle.
const maxNesting = limits.MaxFormDepthCeiling

// withinNesting returns nil when what, a stream painted from one at depth, may
// run within [maxNesting], and otherwise the error that ends the render.
func withinNesting(what string, depth int) error {
	if depth < maxNesting {
		return nil
	}
	return fmt.Errorf("%w: %s nested deeper than %d forms, patterns and Type 3 glyphs", ErrTooLarge, what, maxNesting)
}

// pastLimit returns err, a limit field raises, as an [ErrTooLarge]: it ends the
// render rather than leave out what the limit refuses.
func pastLimit(field string, err error) error {
	return limits.Raisable(field, fmt.Errorf("%w: %w", ErrTooLarge, err))
}

// pastDecoding returns err, of content that does not decode, as one that ends
// the render where a limit refused it: the file is sound, and the page would miss
// the content without a word. Any other err comes back as it is.
func pastDecoding(err error) error {
	switch {
	case errors.Is(err, ErrTooLarge): // names its limit already
		return err
	case errors.Is(err, filter.ErrImageTooLarge):
		return pastLimit("MaxImagePixels", err)
	case errors.Is(err, filter.ErrDecompressionBomb):
		return pastLimit("MaxStreamBytes", err)
	}
	return err
}
