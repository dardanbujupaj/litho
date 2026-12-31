package typography

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/models"
)

func TestShownCodesCountsShownBytes(t *testing.T) {
	str := func(s string) ast.PdfObject { return ast.PdfString(s) }
	ops := []content.Operation{
		{Operator: "Tj", Operands: []ast.PdfObject{str(strings.Repeat("a", 40))}},
		{Operator: "'", Operands: []ast.PdfObject{str(strings.Repeat("b", 30))}},
		{Operator: "\"", Operands: []ast.PdfObject{ast.PdfInt(1), ast.PdfInt(2), str(strings.Repeat("c", 20))}},
		{Operator: "TJ", Operands: []ast.PdfObject{ast.PdfArray{str("dd"), ast.PdfInt(-120), str("eee")}}},
		{Operator: "Tj"},
		{Operator: "re", Operands: []ast.PdfObject{ast.PdfInt(0), ast.PdfInt(0), ast.PdfInt(1), ast.PdfInt(1)}},
	}
	if got, want := shownCodes(ops), int64(40+30+20+5); got != want {
		t.Errorf("shownCodes = %d, want %d", got, want)
	}
}

func TestElementCapacityStaysWithinItsBounds(t *testing.T) {
	if got := elementCapacity(shownCodes(nil)); got != minElementCapacity {
		t.Errorf("elementCapacity(nil) = %d, want %d", got, minElementCapacity)
	}
	long := ast.PdfString(strings.Repeat("x", maxElementCapacity))
	ops := []content.Operation{
		{Operator: "Tj", Operands: []ast.PdfObject{long}},
		{Operator: "Tj", Operands: []ast.PdfObject{long}},
	}
	if got := elementCapacity(shownCodes(ops)); got != maxElementCapacity {
		t.Errorf("elementCapacity = %d, want %d", got, maxElementCapacity)
	}
}

// TestLongPageGrowsItsElementsOnce pins that the elements of a page past
// [maxElementCapacity] get at once the room of every byte its strings show, and
// no more than the page may place.
func TestLongPageGrowsItsElementsOnce(t *testing.T) {
	t.Parallel()
	const shown = 3 * maxElementCapacity
	for most, want := range map[int64]int{0: shown, shown / 2: shown / 2} {
		machine := graphics.NewMachine([4]float64{0, 0, 612, 792})
		machine.TextCodes, machine.MaxGlyphs = shown, most
		elements := make([]models.TextElement, maxElementCapacity)
		if err := processText(t.Context(), "a", unmappedLigatureFont("a"), machine, &elements, nil); err != nil {
			t.Fatal(err)
		}
		// The allocator rounds the room up to one of its sizes.
		if got := cap(elements); got < want || got > want+want/8 {
			t.Errorf("at most %d glyphs: room for %d, want about %d", most, got, want)
		}
	}
}
