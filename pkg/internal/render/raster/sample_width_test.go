package raster

import (
	"image"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/render/geom"
)

// A cell past the range of a 32-bit int must not wrap to the other side of
// the raster.
func TestSampleInReachesFarRightOnEveryWidth(t *testing.T) {
	t.Parallel()
	const w, h = 8, 6
	box := image.Rect(0, 0, w, h)
	want := sampleOf(t, rect(2, 1, w, 4), w, h, box)
	if got := sampleOf(t, rect(2, 1, 1e12, 4), w, h, box); !slices.Equal(got, want) {
		t.Errorf("samples = %v, want %v", got, want)
	}
}

func sampleOf(t *testing.T, p geom.Path, w, h int, box image.Rectangle) []float32 {
	t.Helper()
	s, err := NewShape(t.Context(), p, NonZero, w, h)
	if err != nil {
		t.Fatal(err)
	}
	return mustSample(t, s, box)
}
