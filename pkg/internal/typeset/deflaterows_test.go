package typeset_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"math/rand/v2"
	"os"
	"runtime"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// noise returns a picture of side by side pixels no compressor makes
// smaller, translucent so that its alpha is a stream too.
func noise(side int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: a fixture
	for i := range img.Pix {
		img.Pix[i] = byte(r.Uint32())
	}
	return img
}

// written returns the PDF of one page showing src.
func written(t *testing.T, src *typeset.ImageSource) []byte {
	t.Helper()
	return write(t, &typeset.Document{Pages: []*typeset.Page{{Width: 10, Height: 10, Content: []typeset.Fragment{
		&typeset.Image{Rect: typeset.Rect{Width: 5, Height: 5}, Source: src},
	}}}})
}

// TestEncodeImage_HoldsNoMoreThanTheStoreKeeps checks a picture whose
// streams pass the hold of the [typeset.PictureStore] goes to the file as it
// is compressed: the memory it takes stays near the hold, the PDF is the
// one written from memory, and the store's file is the only one left.
func TestEncodeImage_HoldsNoMoreThanTheStoreKeeps(t *testing.T) {
	img := noise(1500) // 6.75 MB of colours and 2.25 MB of alpha, kept whole
	want := written(t, encode(t, img))

	const hold = 256 << 10
	dir := t.TempDir()
	ctx, store := typeset.WithPictureStore(context.Background(), dir, hold)
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	src, err := typeset.EncodeImage(ctx, img)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	// Two compressors and two buffers that grew to the hold. The race detector
	// drops pooled ones, which are then made again.
	if grew := after.TotalAlloc - before.TotalAlloc; !typeset.RaceEnabled && grew > 2*writer.DeflaterState+8*hold {
		t.Errorf("encoding allocated %d bytes for a hold of %d", grew, hold)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Errorf("%d files in the store's directory, error %v, want its own alone", len(files), err)
	}
	if !bytes.Equal(written(t, src), want) {
		t.Error("the PDF differs from the one of a picture kept in memory")
	}
}

// TestEncodeImage_ChargesItsCompressors checks the state of a picture's
// compressors, one for its colours and one for its alpha, and the bytes
// they make are charged while it is encoded and given back after: a budget
// smaller than them refuses the picture and names the field to raise.
func TestEncodeImage_ChargesItsCompressors(t *testing.T) {
	t.Parallel()
	img := noise(4)
	ctx, budget, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	if err := typeset.ChargeImage(ctx, 4, 4, img.ColorModel()); err != nil {
		t.Fatal(err)
	}
	src, err := typeset.EncodeImage(ctx, img)
	if err != nil {
		t.Fatal(err)
	}
	if peak := budget.Peak(); peak < 2*writer.DeflaterState {
		t.Errorf("a peak of %d bytes, less than two compressors of %d", peak, writer.DeflaterState)
	}
	if held, want := budget.Held(), int64(len(src.Samples)+len(src.Alpha)); held != want {
		t.Errorf("%d bytes held once encoded, want the %d of the streams", held, want)
	}

	small, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: writer.DeflaterState})
	defer done()
	if _, err := typeset.EncodeImage(small, img); !errors.Is(err, limits.ErrMemoryBudget) || limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Errorf("under a budget of one compressor: %v, naming %q", err, limits.Field(err))
	}
}
