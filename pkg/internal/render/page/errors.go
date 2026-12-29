package page

import (
	"errors"
	"fmt"

	"github.com/gotenberg/litho/pkg/internal/limits"
)

// ErrTooLarge reports a render past a budget: a page whose pixels at the
// requested resolution exceed the render pixel budget, the clips one render
// keeps past their share of it, more operators than one render runs, or content
// a budget of [models.Limits] cannot draw, which [limits.Field] then names.
// pkg/pdf re-exports it as pdf.ErrRenderTooLarge.
var ErrTooLarge = errors.New("page render exceeds its budget")

// ErrStopped reports a render [Options.StopOverBudget] or
// [Options.StopCoarseMasks] ended early. It wraps [ErrTooLarge], so every
// construct that stops on a budget stops on it too.
var ErrStopped = fmt.Errorf("%w: render stopped where the caller asked", ErrTooLarge)

// ErrInvalidOptions reports a resolution that is not positive and finite, or
// a CMYK device profile that is not one ([Options.CMYKProfile]). pkg/pdf
// re-exports it as pdf.ErrInvalidRenderOptions.
var ErrInvalidOptions = errors.New("invalid render options")

// pastRenderPixels returns the error of a raster past the render pixel budget,
// which [models.Limits.MaxRenderPixels] raises.
func pastRenderPixels(err error) error {
	return pastLimit("MaxRenderPixels", err)
}

// withinDepth returns nil when what, a stream painted from one at depth, may
// run within [models.Limits.MaxFormDepth], and otherwise the error that ends the
// render.
func (r *renderer) withinDepth(what string, depth int) error {
	lim := limits.WithDefaults(r.doc.Limits()).MaxFormDepth
	if depth < lim {
		return nil
	}
	return pastLimit("MaxFormDepth", fmt.Errorf("%s nested deeper than %d forms, patterns and Type 3 glyphs", what, lim))
}

// pastLimit returns err, a limit field raises, as an [ErrTooLarge]: it ends the
// render rather than leave out what the limit refuses.
func pastLimit(field string, err error) error {
	return limits.Raisable(field, fmt.Errorf("%w: %w", ErrTooLarge, err))
}
