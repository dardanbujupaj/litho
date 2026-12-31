package ooxml

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestDecodePicture_ReducedIconIsNoted reads an icon whose image passes
// MaxImagePixels: it is drawn reduced, and the note says so.
func TestDecodePicture_ReducedIconIsNoted(t *testing.T) {
	t.Parallel()
	ico := imagetest.ICO(imagetest.ICOImage{Width: 64, Height: 64, Bits: 32, Data: pngBytes(t, 64, 64)})
	ctx, _, end := limits.WithBudget(t.Context(), models.Limits{MaxImagePixels: 1024})
	defer end()
	pic, note, err := DecodePicture(ctx, ico, nil, "p")
	if err != nil || pic.Width != 48 || pic.Source.Width >= 64 {
		t.Fatalf("picture %+v, %v; want a reduced one of 48 points", pic, err)
	}
	if !strings.Contains(note, "1024 pixels") {
		t.Errorf("note %q, want the limit of 1024 pixels", note)
	}
}
