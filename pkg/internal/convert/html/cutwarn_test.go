package html

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestConvert_WarnsOfContentCutAtThePageEdge locks the warning of content too
// wide for the page once the shrink to fit ends, and that content that fits, or
// reaches into the margin alone, has none.
func TestConvert_WarnsOfContentCutAtThePageEdge(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, width string
		o           Options
		want        bool
	}{
		{"fits", "300pt", Options{}, false},
		{"shrunk", "420pt", Options{}, false},
		{"past the shrink, in the margin", "470pt", Options{}, false},
		{"past the shrink", "900pt", Options{}, true},
		{"no shrink, in the margin", "320pt", Options{NoShrinkToFit: true}, false},
		{"no shrink", "420pt", Options{NoShrinkToFit: true}, true},
	} {
		tt.o.PreferCSSPageSize = true
		doc := convertDoc(t, `<style>@page{size:360pt 200pt;margin:30pt}body{margin:0}</style><div style="width:`+tt.width+`">a</div>`, tt.o)
		if got := hasWarning(doc.Warnings, warn.PageSetupUnsupported, "is cut at its right edge"); got != tt.want {
			t.Errorf("%s: warned %v, want %v", tt.name, got, tt.want)
		}
	}
}
