package html

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestPageSetup_ChargesTheStylesOfEachPage locks that the page styles an
// :nth() rule makes each page keep are charged, and those of pages alike once.
func TestPageSetup_ChargesTheStylesOfEachPage(t *testing.T) {
	t.Parallel()
	const boxes = `@top-left{content:"a"}@top-center{content:"b"}@top-right{content:"c"}@bottom-left{content:"d"}@bottom-center{content:"e"}@bottom-right{content:"f"}`
	for _, tt := range []struct {
		name, rule string
		refused    bool
	}{
		{"pages alike", "", false},
		{"every page its own", "@page:nth(2){margin:21pt}", true},
	} {
		src := `<style>@page{size:200pt 100pt;margin:20pt;` + boxes + `}` + tt.rule + `p{break-after:page}</style>` + strings.Repeat("<p>a", 1000)
		ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 24 << 20})
		_, err := Convert(ctx, strings.NewReader(src), testFonts(t), Options{PreferCSSPageSize: true})
		held := mem.Err()
		done()
		if tt.refused && (err == nil || !errors.Is(held, limits.ErrMemoryBudget)) || !tt.refused && err != nil {
			t.Errorf("%s: %v, budget %v", tt.name, err, held)
		}
	}
}
