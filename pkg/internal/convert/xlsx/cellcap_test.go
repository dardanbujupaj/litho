package xlsx

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
	"github.com/gotenberg/litho/pkg/models"
)

// TestSheetData_FailsPastTheMemory checks that the cells of a sheet are
// charged as they are read: the ones that fit the memory limit are read, and
// one more fails.
func TestSheetData_FailsPastTheMemory(t *testing.T) {
	t.Parallel()
	data, err := ooxml.Parse(t.Context(), []byte(`<sheetData xmlns="`+nsMain+`">`+strings.Repeat(`<row><c><v>1</v></c><c><v>2</v></c></row>`, 4)+`</sheetData>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	// The structure elements of the cells are given up first, so that the
	// model of the cells alone counts.
	const cellCost = 256
	for room, fail := range map[int64]bool{8: false, 7: true} {
		ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: room * cellCost})
		r := &reader{ctx: ctx, styles: &styleSheet{}, warned: map[string]bool{}}
		err := (&sheetReader{r: r, sh: &sheet.Sheet{Name: "S"}, rowAt: map[int]int{}}).sheetData(data)
		if errors.Is(err, limits.ErrMemoryBudget) != fail || !fail && err != nil {
			t.Errorf("room for %d cells of 8: %v, want failure %t", room, err, fail)
		}
		done()
	}
}
