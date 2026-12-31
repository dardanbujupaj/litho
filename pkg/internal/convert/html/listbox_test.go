package html

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestListBox_ChargesItsRows locks that the rows the size of a select asks
// for are charged to the conversion's memory: a page of a few hundred bytes
// asks for hundreds of thousands.
func TestListBox_ChargesItsRows(t *testing.T) {
	ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	src := strings.Repeat(`<select size=10000></select>`, 20)
	if _, err := convert(ctx, strings.NewReader(src), testFonts(t), Options{}, stubLayout); err == nil {
		t.Error("200,000 rows convert")
	}
	if err := mem.Err(); !errors.Is(err, limits.ErrMemoryBudget) || limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("200,000 rows: %v, want a refusal naming MaxConvertMemoryBytes", err)
	}
}

// TestListBox_RowsShareTheirStyle locks that the options of a list box that
// look alike share one style.
func TestListBox_RowsShareTheirStyle(t *testing.T) {
	p := prep(t, `<select id="s" size="60">`+strings.Repeat(`<option>a</option>`, 50)+`<option selected>b</option></select>`, Options{})
	styles := map[*css.Style]int{}
	for _, row := range byID(t, p.root, "s").Children {
		if row.Kind == layout.Element {
			styles[row.Style]++
		}
	}
	if len(styles) != 3 {
		t.Errorf("60 rows of %d styles, want 3: the options, the selected one and the empty rows", len(styles))
	}
}
