package imagefile

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// cutPicture is a picture file whose data ends early, and the format it is
// reported drawn in part under, [Unknown] for one whose reader fails on it.
type cutPicture struct {
	data    []byte
	partial Format
}

// cutPictures returns a cut picture file of each format.
func cutPictures(t *testing.T) map[string]cutPicture {
	t.Helper()
	pic := ramp(64, 48)
	var p bytes.Buffer
	if err := png.Encode(&p, pic); err != nil {
		t.Fatal(err)
	}
	cut := func(data []byte) []byte { return data[:len(data)*3/4] }
	baseline := imagetest.JPEG(pic, imagetest.JPEGOptions{Components: 3})
	tiff := func(method int) []byte {
		return cut(imagetest.TIFF([]imagetest.TIFFPage{{Image: pic, Compression: method}}, nil))
	}
	jpegTIFF := tiffOf(binary.LittleEndian, tiffTags{tagImageWidth: {64}, tagImageLength: {48}, tagBitsPerSample: {8, 8, 8}, tagSamplesPerPixel: {3}, tagPhotometric: {6}, tagCompression: {7}}, cut(baseline))
	// 24 rows of the 48 in T.6, where a bit of 1 is a white one, and data that
	// holds no row in the one-dimensional codings.
	fax := func(method int) []byte {
		return tiffOf(binary.LittleEndian, tiffTags{tagImageWidth: {64}, tagImageLength: {48}, tagBitsPerSample: {1}, tagPhotometric: {0}, tagCompression: {method}}, bytes.Repeat([]byte{0xFF}, 3))
	}
	rle := lowDepthBMP()
	return map[string]cutPicture{
		"jpeg":             {cut(baseline), JPEG},
		"progressive jpeg": {cut(imagetest.JPEG(pic, imagetest.JPEGOptions{Components: 3, Progressive: true})), JPEG},
		"tiff of jpeg":     {jpegTIFF, TIFF},
		"rle bmp":          {rle[:len(rle)-6], BMP},
		"png":              {cut(p.Bytes()), Unknown},
		"gif":              {cut(seeds()["gif"]), Unknown},
		"webp":             {cut(seeds()["webp"]), Unknown},
		"bmp":              {cut(imagetest.BMP(pic, 24, 96)), Unknown},
		"tiff":             {tiff(imagetest.TIFFNone), Unknown},
		"tiff lzw":         {tiff(imagetest.TIFFLZW), Unknown},
		"tiff deflate":     {tiff(imagetest.TIFFDeflate), Unknown},
		"tiff packbits":    {tiff(imagetest.TIFFPackBits), Unknown},
		"tiff t.4":         {fax(3), Unknown},
		"tiff t.6":         {fax(4), Unknown},
		"tiff huffman":     {fax(2), Unknown},
		"jpeg 2000":        {cut(imagetest.JPX(pic, imagetest.JPXOptions{})), JPEG2000},
		"ico":              {cut(imagetest.ICO(imagetest.ICOImage{Width: 64, Height: 48, Bits: 32, Data: imagetest.DIB(pic, 32)})), Unknown},
	}
}

// TestRead_ReportsAPictureDrawnInPart checks that no picture whose data ends
// early is read in silence: it is reported drawn in part, once, or its reader
// fails, by the route that writes a picture file and by the one that decodes a
// picture placed in a document.
func TestRead_ReportsAPictureDrawnInPart(t *testing.T) {
	t.Parallel()
	for name, tc := range cutPictures(t) {
		for route, read := range map[string]func(context.Context) error{
			"file": func(ctx context.Context) error {
				_, err := Read(ctx, tc.data, Sniff(tc.data), Options{}, func(*Picture) error { return nil })
				return err
			},
			"placed": func(ctx context.Context) error {
				switch tc.partial {
				case JPEG:
					_, err := JPEGImage(ctx, tc.data)
					return err
				case JPEG2000: // [Decode] takes none: a placed one is read as a file is.
					_, err := Read(ctx, tc.data, JPEG2000, Options{}, func(*Picture) error { return nil })
					return err
				}
				_, err := Decode(ctx, tc.data)
				return err
			},
		} {
			ctx, partial := WithPartialPictures(Labelled(t.Context(), "the photograph"))
			first, again := read(ctx), read(ctx)
			w := partial.Warnings()
			if tc.partial == Unknown {
				if first == nil || len(w) != 0 {
					t.Errorf("%s, %s: %v with warnings %v, want an error alone", name, route, first, w)
				}
				continue
			}
			if err := errors.Join(first, again); err != nil {
				t.Errorf("%s, %s: %v", name, route, err)
			}
			if len(w) != 1 || w[0].Code != warn.PictureUnreadable || w[0].Effect != warn.Omitted ||
				w[0].Message != "the photograph is drawn in part: its "+tc.partial.String()+" data is damaged or ends early" {
				t.Errorf("%s, %s: warnings %+v, want one of the %s data", name, route, w, tc.partial)
			}
		}
	}
}

// TestRead_ReportsNoWholePicture checks that a whole picture of each format is
// read without a warning, and that a cut one is without a collector.
func TestRead_ReportsNoWholePicture(t *testing.T) {
	t.Parallel()
	ctx, partial := WithPartialPictures(t.Context())
	for name, data := range seeds() {
		if _, err := Read(ctx, data, Sniff(data), Options{}, func(*Picture) error { return nil }); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if w := partial.Warnings(); len(w) != 0 {
		t.Errorf("warnings %v of whole pictures", w)
	}
	if _, err := JPEGImage(t.Context(), cutPictures(t)["jpeg"].data); err != nil {
		t.Errorf("a cut JPEG without a collector: %v", err)
	}
}

// TestReduced_ReportsAPictureDrawnInPart checks that a cut JPEG read reduced is
// reported as one written as it is.
func TestReduced_ReportsAPictureDrawnInPart(t *testing.T) {
	t.Parallel()
	pic := image.NewNRGBA(image.Rect(0, 0, 400, 200))
	data := imagetest.JPEG(pic, imagetest.JPEGOptions{Components: 3})
	for _, tc := range []struct {
		data []byte
		want int
	}{{data, 0}, {data[:len(data)*3/4], 1}} {
		ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxImagePixels: 1000})
		ctx, partial := WithPartialPictures(ctx)
		if _, _, _, err := ReadReduced(ctx, tc.data); err != nil {
			t.Fatal(err)
		}
		done()
		w := partial.Warnings()
		if len(w) != tc.want || tc.want == 1 && !strings.HasPrefix(w[0].Message, "a picture is drawn in part: its JPEG data") {
			t.Errorf("%d bytes of %d: warnings %v, want %d", len(tc.data), len(data), w, tc.want)
		}
	}
}
