package picture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/svg"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
	"github.com/gotenberg/litho/pkg/models"
)

// TestSVGSize checks an SVG page's size: its width and height, one of them
// through the view box's ratio, else the view box, else 300 by 150 CSS
// pixels.
func TestSVGSize(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, attrs string
		w, h        float64
	}{
		{"both", `width="96" height="48" viewBox="0 0 400 200"`, 72, 36},
		{"width and ratio", `width="120" viewBox="0 0 400 200"`, 90, 45},
		{"view box", `viewBox="0,0 , 400 200"`, 300, 150},
		{"negative view box", `viewBox="0 0 -1 20"`, 225, 112.5},
		{"nothing", "", 225, 112.5},
	} {
		doc, err := svg.Parse(t.Context(), []byte("<svg xmlns='http://www.w3.org/2000/svg' "+tc.attrs+"/>"), svg.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if w, h := svgSize(doc); w != tc.w || h != tc.h {
			t.Errorf("%s: %v by %v, want %v by %v", tc.name, w, h, tc.w, tc.h)
		}
	}
}

// TestSVGTitle checks that a drawing's title and description are read
// wherever they stand among the root's children, in the encoding of the
// file: the title names the document, and one of them describes the figure.
func TestSVGTitle(t *testing.T) {
	t.Parallel()
	const root = `<svg xmlns="http://www.w3.org/2000/svg" width="20" height="20">`
	rects := strings.Repeat(`<rect width="9" height="9"/>`, 3000)
	utf16 := func(s string) string {
		out := []byte("\xff\xfe")
		for _, c := range []byte(s) {
			out = append(out, c, 0)
		}
		return string(out)
	}
	for _, tc := range []struct{ name, src, title, alt string }{
		{"after many elements", root + rects + "<title>A \n title</title></svg>", "A title", "A title"},
		{"a description alone", root + rects + "<desc>What it shows</desc></svg>", "", "What it shows"},
		{"of a child", root + "<g><title>Not it</title></g></svg>", "", ""},
		{"in utf-16", utf16(`<?xml version="1.0" encoding="UTF-16"?>` + root + "<title>A title</title></svg>"), "A title", "A title"},
	} {
		doc, err := convert([]byte(tc.src), Options{})
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if doc.Metadata.Title != tc.title || doc.Structure.Kids[0].Alt != tc.alt {
			t.Errorf("%s: title %q, figure %q, want %q and %q", tc.name, doc.Metadata.Title, doc.Structure.Kids[0].Alt, tc.title, tc.alt)
		}
	}
}

// TestOrientation_DrawsTheStoredCornersWhereTheTagSays checks that each
// orientation's transform takes the stored picture's corners to the
// corners EXIF 2.32, 4.6.4 names for them on the displayed one.
func TestOrientation_DrawsTheStoredCornersWhereTheTagSays(t *testing.T) {
	t.Parallel()
	const w, h = 4, 2
	apply := func(m typeset.Matrix, x, y float64) (float64, float64) {
		return m.A*x + m.C*y + m.E, m.B*x + m.D*y + m.F
	}
	// Where the stored top-left corner lands for each orientation, on a
	// displayed picture of w by h (1 to 4) or h by w (5 to 8).
	want := map[int][2]float64{1: {0, 0}, 2: {w, 0}, 3: {w, h}, 4: {0, h}, 5: {0, 0}, 6: {h, 0}, 7: {h, w}, 8: {0, w}}
	for o, p := range want {
		if x, y := apply(orientation(o, w, h), 0, 0); x != p[0] || y != p[1] {
			t.Errorf("orientation %d: the top-left corner lands at %v, %v, want %v", o, x, y, p)
		}
	}
}

// convert converts data with o under a default budget.
func convert(data []byte, o Options) (*typeset.Document, error) {
	ctx, _, end := limits.WithBudget(context.Background(), limits.WithDefaults(models.Limits{}))
	defer end()
	return Convert(ctx, bytes.NewReader(data), nil, o)
}

// TestConvert_ClassifiesItsErrors checks the sentinels a conversion ends
// with: malformed for what is no image or does not read, too large past
// the input cap or the pixel cap, too many pages past the page cap.
func TestConvert_ClassifiesItsErrors(t *testing.T) {
	t.Parallel()
	img := image.NewGray(image.Rect(0, 0, 4, 4))
	pages := imagetest.TIFF([]imagetest.TIFFPage{{Image: img, Compression: imagetest.TIFFNone}, {Image: img, Compression: imagetest.TIFFNone}}, nil)
	for _, tc := range []struct {
		name string
		data []byte
		o    Options
		want error
	}{
		{"text", []byte("plain text"), Options{}, office.ErrMalformed},
		{"pixels its data cannot hold", imagetest.PNGBomb(), Options{}, office.ErrMalformed},
		{"BMP past the pixel cap", imagetest.BMPBomb(), Options{}, limits.ErrImageTooLarge},
		{"input cap", pages, Options{MaxInputBytes: 16}, limits.ErrInputTooLarge},
		{"page cap", pages, Options{MaxPages: 1}, limits.ErrTooManyPages},
		{"SVG entities in a ring", []byte(`<!DOCTYPE svg [<!ENTITY a "x&b;"><!ENTITY b "y&a;">]><svg><text>&a;</text></svg>`), Options{}, office.ErrMalformed},
		{"SVG entities past the memory budget", []byte(`<!DOCTYPE svg [<!ENTITY b "` + strings.Repeat("x", 1<<19) + `">]><svg><text>` + strings.Repeat("&b;", 4000) + `</text></svg>`), Options{}, limits.ErrMemoryBudget},
	} {
		if _, err := convert(tc.data, tc.o); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
	doc, err := convert(pages, Options{})
	if err != nil || len(doc.Pages) != 2 || len(doc.Structure.Kids) != 2 || doc.Structure.Kids[1].Role != "Figure" {
		t.Errorf("two pages: %v", err)
	}
}

// TestConvert_KeepsThePagesItCanPrint checks the pages of a TIFF file that
// holds one that does not read: the others print, with a warning of the page
// left out. One past the pixel cap ends the conversion.
func TestConvert_KeepsThePagesItCanPrint(t *testing.T) {
	t.Parallel()
	page := imagetest.TIFFPage{Image: image.NewGray(image.Rect(0, 0, 4, 4)), Compression: imagetest.TIFFNone}
	large := imagetest.TIFFPage{Image: image.NewGray(image.Rect(0, 0, 30, 30)), Compression: imagetest.TIFFNone}
	other := page
	other.Compression = 99
	for _, tc := range []struct {
		name  string
		pages []imagetest.TIFFPage
		o     Options
		want  int
		code  warn.Code
		err   error
	}{
		{"every page", []imagetest.TIFFPage{page, page}, Options{MaxPages: 2}, 2, warn.Code{}, nil},
		{"the first page past the pixel cap", []imagetest.TIFFPage{large, page}, Options{}, 0, warn.Code{}, limits.ErrImageTooLarge},
		{"the last page past the pixel cap", []imagetest.TIFFPage{page, large}, Options{}, 0, warn.Code{}, limits.ErrImageTooLarge},
		{"every page past the pixel cap", []imagetest.TIFFPage{large, large}, Options{}, 0, warn.Code{}, limits.ErrImageTooLarge},
		{"a page of a compression not read", []imagetest.TIFFPage{other, page}, Options{}, 1, warn.PictureUnreadable, nil},
	} {
		data := imagetest.TIFF(tc.pages, nil)
		for _, strict := range []bool{false, true} {
			ctx, budget, end := limits.WithBudget(t.Context(), limits.WithDefaults(models.Limits{MaxImagePixels: 100}))
			if strict {
				budget.SetStrict()
			}
			doc, err := Convert(ctx, bytes.NewReader(data), nil, tc.o)
			end()
			if tc.err != nil {
				if !errors.Is(err, tc.err) || limits.Field(err) != "MaxImagePixels" {
					t.Errorf("%s, strict %t: %v, want %v", tc.name, strict, err, tc.err)
				}
				continue
			}
			if err != nil || len(doc.Pages) != tc.want {
				t.Errorf("%s, strict %t: %d pages, %v, want %d", tc.name, strict, len(doc.Pages), err, tc.want)
				continue
			}
			left := slices.ContainsFunc(doc.Warnings, func(w typeset.Warning) bool { return w.Code == tc.code && w.Effect == warn.Omitted })
			if left != (tc.code != warn.Code{}) {
				t.Errorf("%s, strict %t: warnings %+v, want one of %v", tc.name, strict, doc.Warnings, tc.code)
			}
		}
	}
}

// TestConvert_DescribesTheFigure locks the description of each page's
// Figure: what the file defines as the picture's description, else its
// title, as an SVG file's title describes its picture (ISO 14289-1, 7.3);
// a picture its file says nothing of has none.
//
// # Corpus evidence
//
//   - litho/image jpeg-progressive and webp-icc-exif: an EXIF
//     ImageDescription, the picture's title, and no other description;
//     their Figures without one failed PDF/UA-1 and PDF/UA-2.
func TestConvert_DescribesTheFigure(t *testing.T) {
	t.Parallel()
	img := image.NewGray(image.Rect(0, 0, 4, 4))
	var plain bytes.Buffer
	if err := png.Encode(&plain, img); err != nil {
		t.Fatal(err)
	}
	exif := imagetest.EXIF(imagetest.EXIFOptions{Title: "A title"})
	for _, tc := range []struct {
		name string
		data []byte
		want []string
	}{
		{"jpeg titled", imagetest.JPEG(img, imagetest.JPEGOptions{Components: 1, EXIF: exif}), []string{"A title"}},
		{"png described and titled", imagetest.WithPNGChunks(plain.Bytes(),
			imagetest.PNGChunk{Type: "tEXt", Data: []byte("Title\x00T")},
			imagetest.PNGChunk{Type: "tEXt", Data: []byte("Description\x00D")}), []string{"D"}},
		{"png", plain.Bytes(), []string{""}},
		{"tiff pages", imagetest.TIFF([]imagetest.TIFFPage{{Image: img, Compression: imagetest.TIFFNone, Description: "One"}, {Image: img, Compression: imagetest.TIFFNone}}, nil), []string{"One", ""}},
	} {
		doc, err := convert(tc.data, Options{})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var got []string
		for _, k := range doc.Structure.Kids {
			got = append(got, k.Alt)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: descriptions %q, want %q", tc.name, got, tc.want)
		}
	}
}

// FuzzConvert converts attacker-controlled bytes: no panic, and an error
// only of the sentinels a conversion documents.
func FuzzConvert(f *testing.F) {
	pic := image.NewNRGBA(image.Rect(0, 0, 12, 8))
	for i := range pic.Pix {
		pic.Pix[i] = uint8(i * 7)
	}
	gray := image.NewGray(image.Rect(0, 0, 9, 9))
	gray.SetGray(3, 3, color.Gray{Y: 200})
	for _, data := range [][]byte{
		imagetest.JPEG(pic, imagetest.JPEGOptions{Components: 3, EXIF: imagetest.EXIF(imagetest.EXIFOptions{Orientation: 5})}),
		imagetest.TIFF([]imagetest.TIFFPage{{Image: gray, Compression: imagetest.TIFFPackBits}}, nil),
		imagetest.RIFFWebP(imagetest.Chunk{FourCC: "VP8L", Body: imagetest.VP8L(pic)}),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><title>t</title><rect width="5" height="5"/></svg>`),
		corpusMetafile(f, "images-formats/word/media/image7.emf"),
		corpusMetafile(f, "images-formats/word/media/image8.wmf"),
		compress(f, corpusMetafile(f, "images-formats/word/media/image7.emf")),
		compress(f, []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><rect width="5" height="5"/></svg>`)),
		plusOnly(),
	} {
		f.Add(data)
		f.Add(data[:len(data)/2])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		ctx, _, end := limits.WithBudget(context.Background(), limits.WithDefaults(models.Limits{MaxImagePixels: 1 << 16, MaxConvertMemoryBytes: 64 << 20}))
		defer end()
		_, err := Convert(ctx, bytes.NewReader(data), nil, Options{MaxPages: 4})
		if err != nil && !errors.Is(err, office.ErrMalformed) && !errors.Is(err, limits.ErrInputTooLarge) &&
			!errors.Is(err, limits.ErrTooManyPages) && !errors.Is(err, typeset.ErrInvalidImage) {
			t.Fatalf("undocumented error: %v", err)
		}
	})
}

// TestConvert_PictureSizedPagePassesAnnexC states the rule of a page sized
// from its content: a picture taller than the 14,400 points of ISO
// 32000-1, Annex C.2, an informative limit, takes a page of its natural
// size, with no warning, up to [typeset.FittedPageLimit] of the version;
// PDF 1.4 stops at 32,767 points, its largest real number, and a paper
// keeps the 14,400 point bound.
func TestConvert_PictureSizedPagePassesAnnexC(t *testing.T) {
	t.Parallel()
	tall := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="50000"><rect width="100" height="50000" fill="red"/></svg>`)
	for _, tc := range []struct {
		name   string
		o      Options
		h      float64
		fitted bool
		warned bool
	}{
		{"natural size", Options{}, 37500, true, false},
		{"PDF 1.4", Options{Version: typeset.Version14}, 32767, true, true},
	} {
		doc, err := convert(tall, tc.o)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		pg := doc.Pages[0]
		if pg.Height != tc.h || pg.Fitted != tc.fitted || (len(doc.Warnings) > 0) != tc.warned {
			t.Errorf("%s: page %vx%v fitted %v, warnings %+v; want %v tall, fitted %v, warned %v", tc.name, pg.Width, pg.Height, pg.Fitted, doc.Warnings, tc.h, tc.fitted, tc.warned)
		}
		if err := doc.Validate(t.Context()); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	doc, err := convert(tall, Options{PageWidth: 595, PageHeight: 842})
	if err != nil {
		t.Fatal(err)
	}
	if pg := doc.Pages[0]; pg.Height != 842 || pg.Fitted {
		t.Errorf("on a paper: page %vx%v fitted %v; want the paper", pg.Width, pg.Height, pg.Fitted)
	}
}

// TestConvert_ChargesTheDrawing checks that the budget holds what a
// drawing's page holds until the page is written: a path of many short
// segments, whose fragment holds more than its source.
func TestConvert_ChargesTheDrawing(t *testing.T) {
	t.Parallel()
	held := func(n int) (int64, int64) {
		var b strings.Builder
		b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100">`)
		b.WriteString(`<path fill="none" stroke="red" d="M0 0`)
		for i := range n {
			fmt.Fprintf(&b, "L%d %d", i%10, i%9)
		}
		b.WriteString(`"/>`)
		b.WriteString(`</svg>`)
		ctx, mem, end := limits.WithBudget(context.Background(), limits.WithDefaults(models.Limits{}))
		defer end()
		doc, err := Convert(ctx, strings.NewReader(b.String()), nil, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return mem.Held(), typeset.ContentCost(doc.Pages[0].Content)
	}
	h1, c1 := held(10_000)
	h2, c2 := held(20_000)
	if h2-h1 < c2-c1 {
		t.Errorf("10,000 more segments hold %d more bytes charged, under the %d their fragment holds", h2-h1, c2-c1)
	}
}
