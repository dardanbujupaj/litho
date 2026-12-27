package limits_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

func TestStops_TellsTheEndOfAConversionFromAConstruct(t *testing.T) {
	t.Parallel()
	_, b, done := limits.WithBudget(context.Background(), models.Limits{MaxImagePixels: 100, MaxConvertMemoryBytes: 1000})
	defer done()
	tooLarge := b.CheckPicture(20, 20)
	refusal := b.Charge(2000, "pictures")
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"nil":                 {err: nil, want: false},
		"cancelled":           {err: fmt.Errorf("reading: %w", context.Canceled), want: true},
		"deadline":            {err: context.DeadlineExceeded, want: true},
		"budget refusal":      {err: fmt.Errorf("decoding: %w", refusal), want: true},
		"cap":                 {err: fmt.Errorf("%w: more than 10 parts", limits.ErrInputTooLarge), want: true},
		"sub-layout pages":    {err: fmt.Errorf("%w: more than 1", limits.ErrTooManyPages), want: false},
		"picture past pixels": {err: tooLarge, want: false},
		"decode error":        {err: errors.New("png: invalid format"), want: false},
	} {
		if got := limits.Stops(tc.err); got != tc.want {
			t.Errorf("%s: Stops(%v) = %v, want %v", name, tc.err, got, tc.want)
		}
	}
	if !errors.Is(refusal, limits.ErrMemoryBudget) || !errors.Is(refusal, limits.ErrInputTooLarge) {
		t.Errorf("refusal %v does not wrap both ErrMemoryBudget and ErrInputTooLarge", refusal)
	}
}

// TestField_NamesTheLimitToRaise checks the field each error of a limit names,
// and that a refusal no field lifts names none.
func TestField_NamesTheLimitToRaise(t *testing.T) {
	t.Parallel()
	budget := func(l models.Limits) *limits.Budget {
		_, b, done := limits.WithBudget(context.Background(), l)
		t.Cleanup(done)
		return b
	}
	strict := budget(models.Limits{MaxImagePixels: 100})
	strict.SetStrict()
	shared := budget(models.Limits{})
	if _, err := shared.Lease(t.Context(), limits.NewPool(1<<20, 1, nil).Conversion(t.Context()), false); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"nil":                      {},
		"memory":                   {budget(models.Limits{MaxConvertMemoryBytes: 1}).Charge(2, "pictures"), "MaxConvertMemoryBytes"},
		"memory conversions share": {shared.Charge(1<<30, "pictures"), ""},
		"output":                   {budget(models.Limits{MaxConvertOutputBytes: 1}).ChargeOutput(2, "pages"), "MaxConvertOutputBytes"},
		"pages":                    {limits.TooManyPages(2), "MaxConvertPages"},
		"pixels":                   {strict.CheckPicture(20, 20), "MaxImagePixels"},
		"source":                   {limits.SourceTooLong(2), "MaxConvertInputBytes"},
		"source at the ceiling":    {limits.SourceTooLong(limits.MaxConvertInputBytesCeiling), ""},
		"a fixed cap":              {fmt.Errorf("%w: more than 10 parts", limits.ErrInputTooLarge), ""},
	} {
		if got := limits.Field(fmt.Errorf("converting: %w", tc.err)); got != tc.want || (tc.err == nil) != (name == "nil") {
			t.Errorf("%s: Field(%v) = %q, want %q", name, tc.err, got, tc.want)
		}
	}
}
