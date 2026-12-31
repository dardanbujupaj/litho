package typeset_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// jp2Of returns a gray JP2 file whose headers state width by height pixels
// in one tile, over the data of a single pixel.
func jp2Of(t *testing.T, width, height uint32) []byte {
	t.Helper()
	data := imagetest.JPX(image.NewGray(image.Rect(0, 0, 1, 1)), imagetest.JPXOptions{})
	ihdr, siz := bytes.Index(data, []byte("ihdr")), bytes.Index(data, []byte{0xFF, 0x51})
	if ihdr < 0 || siz < 0 {
		t.Fatal("the fixture has no image header")
	}
	binary.BigEndian.PutUint32(data[ihdr+4:], height)
	binary.BigEndian.PutUint32(data[ihdr+8:], width)
	// SIZ: its marker, Lsiz and Rsiz before Xsiz, Ysiz, XOsiz, YOsiz, XTsiz
	// and YTsiz (ITU-T T.800, A.5.1).
	for at, v := range map[int]uint32{6: width, 10: height, 22: width, 26: height} {
		binary.BigEndian.PutUint32(data[siz+at:], v)
	}
	return data
}

// TestJPXImage_FollowsMaxImagePixels checks the samples a JP2 file may hold
// follow the caller's MaxImagePixels, where the file is given and where the
// document is written: a picture past the default cap is written under a
// raised one, and one past a lowered cap fails with the field to raise.
func TestJPXImage_FollowsMaxImagePixels(t *testing.T) {
	t.Parallel()
	const w, h = 30_000, 15_000 // 450 million samples, 400 million by default
	data := jp2Of(t, w, h)

	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxImagePixels: w * h})
	defer done()
	src, err := typeset.JPXImage(ctx, data, w, h, typeset.ImageLayout{Components: 1})
	if err != nil {
		t.Fatalf("under a raised MaxImagePixels: %v", err)
	}
	doc := &typeset.Document{Pages: []*typeset.Page{{Width: 10, Height: 10, Content: []typeset.Fragment{
		&typeset.Image{Rect: typeset.Rect{Width: 5, Height: 3}, Source: src},
	}}}}
	if err := typeset.Write(ctx, doc, io.Discard, typeset.Options{}); err != nil {
		t.Errorf("writing under a raised MaxImagePixels: %v", err)
	}

	_, err = typeset.JPXImage(context.Background(), data, w, h, typeset.ImageLayout{Components: 1})
	if !errors.Is(err, typeset.ErrLimitExceeded) || limits.Field(err) != "MaxImagePixels" {
		t.Errorf("under the default limits: %v, naming %q", err, limits.Field(err))
	}
}

// TestWrite_ChargesTheJPXFileItReadsBack checks a JP2 file kept in the
// picture store's file is charged to the memory budget while the writer
// reads it back to check it.
func TestWrite_ChargesTheJPXFileItReadsBack(t *testing.T) {
	t.Parallel()
	// Bytes past the end of the codestream make the file large.
	data := append(jp2Of(t, 1, 1), make([]byte, 8<<20)...)
	ctx, store := typeset.WithPictureStore(context.Background(), t.TempDir(), 1)
	defer func() { _ = store.Close() }()
	src, err := typeset.JPXImage(ctx, data, 1, 1, typeset.ImageLayout{Components: 1})
	if err != nil {
		t.Fatal(err)
	}
	doc := &typeset.Document{Pages: []*typeset.Page{{Width: 10, Height: 10, Content: []typeset.Fragment{
		&typeset.Image{Rect: typeset.Rect{Width: 5, Height: 3}, Source: src},
	}}}}
	bctx, budget, done := limits.WithBudget(ctx, models.Limits{})
	defer done()
	if err := typeset.Write(bctx, doc, io.Discard, typeset.Options{}); err != nil {
		t.Fatal(err)
	}
	if peak := budget.Peak(); peak < int64(len(data)) {
		t.Errorf("a peak of %d bytes, less than the %d of the file read back", peak, len(data))
	}
}

// TestWrite_ChargesAnICCProfile checks a profile the writer keeps to tell the
// next picture's from it is charged once, however many pictures have it.
func TestWrite_ChargesAnICCProfile(t *testing.T) {
	t.Parallel()
	profile := append(imagetest.ICCProfile("RGB ", 2), make([]byte, 3<<20)...)
	var content []typeset.Fragment
	for range 4 {
		src, err := typeset.EncodeLayout(context.Background(), 1, 1, typeset.ImageLayout{BitsPerComponent: 8, Components: 3, ICC: bytes.Clone(profile)},
			rowsOf(make([]byte, 3), 3), nil)
		if err != nil {
			t.Fatal(err)
		}
		content = append(content, &typeset.Image{Rect: typeset.Rect{Width: 5, Height: 5}, Source: src})
	}
	ctx, budget, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	doc := &typeset.Document{Pages: []*typeset.Page{{Width: 10, Height: 10, Content: content}}}
	if err := typeset.Write(ctx, doc, io.Discard, typeset.Options{}); err != nil {
		t.Fatal(err)
	}
	if peak, n := budget.Peak(), int64(len(profile)); peak < n || peak > 2*n {
		t.Errorf("a peak of %d bytes for one profile of %d", peak, n)
	}
}

// TestJPEGLayout_ChargesItsProfile checks the ICC profile a JPEG is read in is
// charged to the memory budget while the picture is held, as every other
// picture's is.
func TestJPEGLayout_ChargesItsProfile(t *testing.T) {
	t.Parallel()
	var file bytes.Buffer
	if err := jpeg.Encode(&file, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	profile := make([]byte, 100_000)
	if _, err := typeset.JPEGLayout(ctx, file.Bytes(), typeset.ImageLayout{Components: 1, ICC: profile}); err != nil {
		t.Fatal(err)
	}
	if want := int64(len(profile) + file.Len()); mem.Held() < want {
		t.Errorf("%d bytes charged, want the %d of the file and its profile", mem.Held(), want)
	}
}
