package ooxml

import (
	"context"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestOpenPart_ChargesTheNestedPackages charges the bytes of each package
// opened from a part, and the elements of its parts, to the memory budget:
// packages that fit it one by one are refused together.
func TestOpenPart_ChargesTheNestedPackages(t *testing.T) {
	t.Parallel()
	in := minimalPackage()
	in["many.xml"] = "<r>" + strings.Repeat("<e/>", 20_000) + "</r>"
	inner := string(buildZip(t, in))
	files := minimalPackage()
	files["inner.docx"] = inner
	data := buildZip(t, files)
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 16 << 20})
	defer done()
	p, err := Open(ctx, data)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		before := mem.Held()
		n, err := p.OpenPart(ctx, "inner.docx")
		if err == nil {
			_, err = n.ParseXML(ctx, "many.xml", nil)
		}
		if i < 3 && (err != nil || mem.Held()-before < int64(len(inner))+4*elementsPerCharge*limits.XMLElementCost) {
			t.Errorf("package %d: %v, %d bytes charged", i, err, mem.Held()-before)
		}
		if i == 3 && limits.Field(err) != "MaxConvertMemoryBytes" {
			t.Errorf("fourth package: %v, want the budget's refusal", err)
		}
	}
}
