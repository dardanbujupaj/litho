package limits

import (
	"context"
	"errors"
	"fmt"
)

// Sentinel errors for resource budgets.
var (
	// ErrInvalid is returned by [Validate] when a budget is negative
	// or above its ceiling. pkg/pdf re-exports it as pdf.ErrInvalidLimits.
	ErrInvalid = errors.New("invalid resource limits")

	// ErrPageContentTooLarge is returned, wrapped in an error naming the
	// bound, when the decoded content of one page or form XObject, summed
	// across its /Contents array, passes [MaxPageContentBytes]. Every
	// reader of page content's operators refuses such a page with it, and
	// the form XObject that draws a page past MaxStreamBytes. So does a reader
	// of a page's text for a form nested past MaxFormDepth, and for a page of
	// more glyphs than [MaxPageGlyphs], and the reader of its tables for one of
	// more cells than [MaxTableCells]. pkg/pdf re-exports it as
	// pdf.ErrPageContentTooLarge.
	ErrPageContentTooLarge = errors.New("page content exceeds the page content limit")

	// ErrFormContentTooLarge is the [ErrPageContentTooLarge] of a page whose
	// forms, their content counted for every Do that draws them, pass
	// [MaxPageContentBytes].
	ErrFormContentTooLarge = fmt.Errorf("%w: the forms it draws, counted at each drawing, take more than the limit", ErrPageContentTooLarge)

	// ErrInputTooLarge is returned, wrapped in an error naming the cap, by
	// every converter for a source past one of its size caps: its bytes,
	// its package entries, its elements, its cells, its boxes, the memory
	// it would hold. It names no format: pkg/pdf names the format and
	// re-exports it as pdf.ErrConvertInputTooLarge.
	ErrInputTooLarge = errors.New("conversion input too large")

	// ErrTooManyPages is returned, wrapped in an error naming the cap, by
	// every converter whose layout needs more pages than
	// [models.Limits.MaxConvertPages] ([TooManyPages]). pkg/pdf re-exports
	// it as pdf.ErrConvertTooManyPages.
	ErrTooManyPages = errors.New("too many pages")

	// ErrMemoryBudget is returned, wrapped in an error naming what was being
	// held, when a charge would take a conversion's [Budget] past its limit.
	// It wraps [ErrInputTooLarge]: a source the budget cannot hold is too
	// large.
	ErrMemoryBudget = fmt.Errorf("%w: memory budget exceeded", ErrInputTooLarge)

	// ErrOutputTooLarge is returned, wrapped in an error naming what was
	// being written, when a conversion's file would pass
	// [models.Limits.MaxConvertOutputBytes] ([Budget.ChargeOutput],
	// [Budget.LimitOutput]). It wraps [ErrInputTooLarge]: a source whose
	// file passes the bound is too large. pkg/pdf re-exports it as
	// pdf.ErrConvertOutputTooLarge.
	ErrOutputTooLarge = fmt.Errorf("%w: output limit exceeded", ErrInputTooLarge)

	// ErrPictureTooLarge is returned, wrapped in an error naming the size, by
	// [Budget.ChargePicture] for a picture past [models.Limits.MaxImagePixels].
	// A converter reads such a picture reduced, or ends with
	// [Budget.RefusePicture].
	ErrPictureTooLarge = errors.New("picture too large")

	// ErrPictureEmpty is returned, wrapped in an error naming the size, by
	// [Budget.ChargePicture] for a picture without a positive side.
	ErrPictureEmpty = errors.New("picture without pixels")

	// ErrStreamTooLarge reports a stream that decodes past
	// [models.Limits.MaxStreamBytes]. pkg/internal/filter documents it as
	// filter.ErrDecompressionBomb, and pkg/pdf re-exports it as
	// pdf.ErrStreamTooLarge.
	ErrStreamTooLarge = errors.New("decoded stream exceeds the stream size limit")

	// ErrObjectTooLarge reports an object past [MaxObjectBytes].
	// pkg/internal/core/parser documents it, and pkg/pdf re-exports it as
	// pdf.ErrObjectTooLarge.
	ErrObjectTooLarge = errors.New("object too large")

	// ErrImageTooLarge reports an image past [models.Limits.MaxImagePixels].
	// pkg/pdf re-exports it as pdf.ErrImageTooLarge.
	ErrImageTooLarge = errors.New("image exceeds the pixel budget")

	// ErrPictureLimit is returned, wrapped in an error naming the picture's
	// size and the limit, for a picture past the pixels of a conversion that
	// cannot be read reduced, or whose [Budget.SetStrict] forbids it. It wraps
	// [ErrInputTooLarge], so it stops the conversion ([Stops]), and
	// [ErrImageTooLarge], which tells it from the other caps.
	ErrPictureLimit = fmt.Errorf("%w: %w", ErrInputTooLarge, ErrImageTooLarge)

	// errPastPool is returned, wrapped, for a conversion the memory of its
	// [Pool] cannot hold even alone. It wraps [ErrMemoryBudget], but no field
	// of [models.Limits] raises it.
	errPastPool = fmt.Errorf("%w: past the memory conversions share", ErrMemoryBudget)
)

// raisable is the error of a limit that a field of [models.Limits] raises and
// no sentinel tells from the caps no field raises.
type raisable struct {
	error
	field string
}

func (e raisable) Unwrap() error { return e.error }

// Raisable returns err as the error of a limit that field, the name of a field
// of [models.Limits], raises ([Field]).
func Raisable(field string, err error) error { return raisable{error: err, field: field} }

// Field returns the name of the field of [models.Limits] that raises the limit
// err reports, "" when err reports none or one no field raises. A reader that
// skips what the file damages asks it first: what a limit refuses is sound, and
// leaving it out would lose it without a word. An
// [ErrTooManyPages] is told as the pages of the document: one of a layout of a
// piece of it, such as a header, does not leave its converter.
func Field(err error) string {
	var r raisable
	switch {
	case errors.As(err, &r):
		return r.field
	case errors.Is(err, errPastPool):
		return ""
	case errors.Is(err, ErrMemoryBudget):
		return "MaxConvertMemoryBytes"
	case errors.Is(err, ErrOutputTooLarge):
		return "MaxConvertOutputBytes"
	case errors.Is(err, ErrTooManyPages):
		return "MaxConvertPages"
	case errors.Is(err, ErrImageTooLarge):
		return "MaxImagePixels"
	case errors.Is(err, ErrStreamTooLarge), errors.Is(err, ErrPageContentTooLarge), errors.Is(err, ErrObjectTooLarge):
		return "MaxStreamBytes"
	}
	return ""
}

// SourceTooLong returns the error of a source of more than limit bytes, a
// limit [models.Limits.MaxConvertInputBytes] raises up to its ceiling.
func SourceTooLong(limit int64) error {
	return InputPast(limit, fmt.Errorf("%w: source exceeds %d bytes", ErrInputTooLarge, limit))
}

// InputPast returns err, the error of an input of more than limit bytes, as
// one [models.Limits.MaxConvertInputBytes] raises, unless limit is its ceiling.
func InputPast(limit int64, err error) error {
	if limit >= MaxConvertInputBytesCeiling {
		return err
	}
	return Raisable("MaxConvertInputBytes", err)
}

// TooDeep returns the error of a source whose elements nest deeper than limit,
// its [models.Limits.MaxConvertDepth].
func TooDeep(limit int) error {
	return Raisable("MaxConvertDepth", fmt.Errorf("%w: elements nested deeper than %d", ErrInputTooLarge, limit))
}

// Stops reports whether err ends a conversion wherever it surfaces: the
// context ended, or the input passed a cap, the memory budget or the
// output bound ([ErrInputTooLarge], which [ErrMemoryBudget] and
// [ErrOutputTooLarge] wrap). A converter returns
// such an error. Any other error one construct causes, a picture that does
// not decode, a part that does not parse, a header that passes the pages a
// sub-layout may take, becomes a warning and the conversion goes on
// without the construct.
func Stops(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrInputTooLarge)
}

// Stop ends the conversion of ctx with err when [Stops] says it ends one, for
// a converter that has no error to return where it meets it: the conversion
// returns it at its next checkpoint. It reports whether the conversion ends,
// false for any other err and for a ctx without a [Budget] to refuse it.
func Stop(ctx context.Context, err error) bool {
	if !Stops(err) {
		return false
	}
	if ctx.Err() != nil {
		return true
	}
	b := BudgetFrom(ctx)
	_ = b.Refuse(err) // the conversion returns it
	return b != nil
}

// TooManyPages returns the error of a document of more than limit pages,
// [ErrTooManyPages] in the one wording of every converter. A converter
// returns it as soon as it knows of one page past limit, not how many there
// are.
func TooManyPages(limit int) error {
	return fmt.Errorf("%w: more than %d", ErrTooManyPages, limit)
}
