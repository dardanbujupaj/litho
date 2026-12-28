package css

import (
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestWarnings_KeepALimitReached checks that a limit reached is listed past
// the most warnings a sheet lists: a conversion under strict limits fails for
// it, and never for the warnings left out of the list.
func TestWarnings_KeepALimitReached(t *testing.T) {
	t.Parallel()
	var w warnings
	for i := range maxWarnings + 10 {
		w.add(Warning{Code: warn.CSSUnsupported, Effect: warn.Omitted, Message: fmt.Sprint(i)})
	}
	for _, x := range w.result() {
		if x.Code == warn.LimitReached {
			t.Errorf("%q reports a limit reached", x.Message)
		}
	}
	limit := Warning{Code: warn.LimitReached, Effect: warn.Approximated, Message: "x"}
	w.add(limit)
	if got := w.result(); len(got) != maxWarnings+2 || got[maxWarnings] != limit {
		t.Errorf("%d warnings, want the limit reached among %d", len(got), maxWarnings+2)
	}
}
