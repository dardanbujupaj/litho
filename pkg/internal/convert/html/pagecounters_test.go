package html

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestPageCounters_ChargesEachPage locks that the counters of the page context
// are charged for every page that holds them: a style sheet of a few kilobytes
// names thousands.
func TestPageCounters_ChargesEachPage(t *testing.T) {
	t.Parallel()
	for n, refused := range map[int]bool{1: false, 2000: true} {
		var names strings.Builder
		for i := range n {
			fmt.Fprintf(&names, " c%d", i)
		}
		src := `<style>@page{size:200pt 100pt;margin:20pt;counter-reset:` + names.String() + `;@top-left{content:counter(page)}}p{break-after:page}</style>` + strings.Repeat("<p>a", 300)
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
		_, err := Convert(ctx, strings.NewReader(src), testFonts(t), Options{PreferCSSPageSize: true})
		held := mem.Err()
		done()
		if refused && (err == nil || !errors.Is(held, limits.ErrMemoryBudget) || limits.Field(held) != "MaxConvertMemoryBytes") || !refused && err != nil {
			t.Errorf("%d counters: %v, budget %v", n, err, held)
		}
	}
}
