package office

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/text"
	"github.com/gotenberg/litho/pkg/models"
)

// TestEmbeddedFonts_ManyFaces loads every face a document embeds, however
// many, until their programs pass the memory budget.
func TestEmbeddedFonts_ManyFaces(t *testing.T) {
	program, err := os.ReadFile("../../layout/testdata/Ahem.ttf")
	if err != nil {
		t.Fatal(err)
	}
	const faces = 300
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	var set EmbeddedFonts
	for i := range faces {
		if err := set.Load(ctx, program, "Family "+strconv.Itoa(i), false, false); err != nil {
			t.Fatalf("face %d: %v", i, err)
		}
	}
	if held := int64(faces * len(program)); mem.Held() < held {
		t.Errorf("%d bytes charged for programs of %d", mem.Held(), held)
	}
	if fonts := set.Apply(new(text.Fonts)); fonts == nil {
		t.Error("no fonts")
	}
	for err = nil; err == nil; {
		err = set.Load(ctx, program, "Another family", false, false)
	}
	if limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("error %v, want the budget's refusal", err)
	}
}
