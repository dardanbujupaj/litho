package xlsx

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/sheet"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/ooxml"
)

// TestSheetData_FailsPastTheCells checks that a book of as many cells as
// sheet.MaxCells reads, and that one more fails it.
func TestSheetData_FailsPastTheCells(t *testing.T) {
	t.Parallel()
	data, err := ooxml.Parse(t.Context(), []byte(`<sheetData xmlns="`+nsMain+`">`+strings.Repeat(`<row><c><v>1</v></c><c><v>2</v></c></row>`, 4)+`</sheetData>`), nil)
	if err != nil {
		t.Fatal(err)
	}
	for room, fail := range map[int]bool{8: false, 7: true, 0: true} {
		r := &reader{ctx: context.Background(), styles: &styleSheet{}, warned: map[string]bool{}, cells: sheet.MaxCells - room}
		err := (&sheetReader{r: r, sh: &sheet.Sheet{Name: "S"}, rowAt: map[int]int{}}).sheetData(data)
		if errors.Is(err, limits.ErrInputTooLarge) != fail || !fail && err != nil {
			t.Errorf("room for %d cells of 8: %v, want failure %t", room, err, fail)
		}
	}
}
