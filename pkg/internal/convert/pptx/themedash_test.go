package pptx

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestLine_DashesOfTheThemeAreCharged checks that the dashes of a theme's
// line, which every shape that takes it holds its own copy of, count against
// the memory of a conversion.
func TestLine_DashesOfTheThemeAreCharged(t *testing.T) {
	t.Parallel()
	const style = `<p:style><a:lnRef idx="1"><a:schemeClr val="accent2"/></a:lnRef><a:fillRef idx="0"><a:schemeClr val="accent1"/></a:fillRef><a:effectRef idx="0"><a:schemeClr val="accent1"/></a:effectRef><a:fontRef idx="minor"/></p:style>`
	theme := strings.Replace(testTheme, `</a:solidFill></a:ln>`, `</a:solidFill><a:custDash>`+strings.Repeat(`<a:ds d="100000" sp="100000"/>`, 4000)+`</a:custDash></a:ln>`, 1)
	for shapes, fits := range map[int]bool{1: true, 1000: false} {
		data := zipFiles(t, deckFiles(testDeck{
			slides: []testSlide{{tree: strings.Repeat(sp("S", `<a:prstGeom prst="rect"/>`, style), shapes)}},
			parts:  map[string]string{"ppt/theme/theme1.xml": theme},
		}))
		ctx, _, end := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 32 << 20})
		_, _, _, err := load(ctx, bytes.NewReader(data), testFonts(t), office.Options{})
		if refused := err != nil && errors.Is(context.Cause(ctx), limits.ErrMemoryBudget); refused == fits {
			t.Errorf("%d shapes: error %v, want the memory budget's: %v", shapes, err, !fits)
		}
		end()
	}
}
