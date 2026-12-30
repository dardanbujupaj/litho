package limits

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// TestWhole pins what ends a reading: the first refusal of a limit, and neither
// damage nor what a reading within it is refused.
func TestWhole(t *testing.T) {
	t.Parallel()
	refusal := fmt.Errorf("page 1: %w", ErrStreamTooLarge)
	read := func(ctx context.Context, returned error, errs ...error) (stopped bool, err error) {
		ctx, end := Whole(ctx)
		for _, e := range errs {
			Refused(ctx, e)
		}
		stopped, err = ctx.Err() != nil, returned
		end(&err)
		return stopped, err
	}
	damage := errors.New("damaged")
	for name, tc := range map[string]struct {
		returned error
		met      []error
		stopped  bool
		want     error
	}{
		"nothing met":           {met: []error{nil}},
		"damage":                {met: []error{damage}},
		"damage returned":       {returned: damage, met: []error{damage}, want: damage},
		"refusal":               {met: []error{damage, refusal, ErrObjectTooLarge}, stopped: true, want: refusal},
		"refusal over canceled": {returned: context.Canceled, met: []error{refusal}, stopped: true, want: refusal},
		"refusal returned":      {returned: ErrPageContentTooLarge, met: []error{refusal}, stopped: true, want: ErrPageContentTooLarge},
	} {
		outer, end := Whole(t.Context())
		stopped, err := read(outer, tc.returned, tc.met...)
		if stopped != tc.stopped || !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("%s: stopped %v, %v; want %v, %v", name, stopped, err, tc.stopped, tc.want)
		}
		var outerErr error
		if end(&outerErr); outerErr != nil || outer.Err() != nil {
			t.Errorf("%s: ended the reading around it: %v", name, outerErr)
		}
	}
	Refused(t.Context(), refusal) // outside of a reading: nothing to end
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if stopped, err := read(canceled, context.Canceled); !stopped || !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled reading: stopped %v, %v", stopped, err)
	}
}
