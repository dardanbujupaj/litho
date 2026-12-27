package pdf

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// metafileWithText returns an EMF of 80 by 45 millimetres holding vectors
// and text in Calibri, one of the litho/docx corpus's parts.
func metafileWithText(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "test", "integration", "corpus", "litho", "docx", "parts", "metafile-pictures", "word", "media", "image1.emf"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestFromImage_ConvertsAMetafile checks an EMF file, as it is and
// gzip-compressed: a page the size its frame states or the paper asked
// for, no picture on it, its text extracted, and a family no face is
// installed for reported.
func TestFromImage_ConvertsAMetafile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	emf := metafileWithText(t)
	var emz bytes.Buffer
	zw := gzip.NewWriter(&emz)
	if _, err := zw.Write(emf); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		opts []ImageOption
		w, h float64
	}{
		{"emf", emf, nil, 80 * 72 / 25.4, 45 * 72 / 25.4},
		{"emz", emz.Bytes(), nil, 80 * 72 / 25.4, 45 * 72 / 25.4},
		{"on paper", emf, []ImageOption{WithPaper(models.PaperA4)}, models.PaperA4.Width, models.PaperA4.Height},
	} {
		r, _, report := convertImageFile(t, tc.data, tc.opts...)
		if w, h := pageSize(t, r, 1); !near(w, tc.w) || !near(h, tc.h) {
			t.Errorf("%s: page %v by %v, want %v by %v", tc.name, w, h, tc.w, tc.h)
		}
		if text, err := r.ExtractText(ctx, 1); err != nil || !strings.Contains(text, "Quarterly sales") {
			t.Errorf("%s: text %q, %v, want the picture's", tc.name, text, err)
		}
		if images, err := r.ExtractImages(ctx, 1); err != nil || len(images) != 0 {
			t.Errorf("%s: %d images, %v, want none", tc.name, len(images), err)
		}
		if len(report.Warnings) != 0 {
			t.Errorf("%s: warnings %v", tc.name, report.Warnings)
		}
	}
	rep, err := FromImage(bytes.NewReader(emf), WithConvertFontDirs(missingFontsDir(t))).WriteTo(ctx, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(rep.MissingFonts, func(f models.MissingFont) bool { return f.Family == "Calibri" }) {
		t.Errorf("MissingFonts = %+v, want Calibri", rep.MissingFonts)
	}
}

// TestFromImage_RemediatesAMetafileToPDFUA checks that a metafile's page
// passes PDF/UA-1 once its figure is described.
func TestFromImage_RemediatesAMetafileToPDFUA(t *testing.T) {
	t.Parallel()
	_, err := NewPipeline().Convert(FromImage(bytes.NewReader(metafileWithText(t)), WithConvertFontDirs(convertFontDir(t)))).Apply(func(ctx context.Context, w *Writer) error {
		w.SetMetadata(models.Metadata{Title: "Sales"})
		rep, err := w.RemediatePDFUA(ctx, models.PDFUA1, WithLanguage("en"), WithFigureAltText("Sales by region"))
		if err == nil && len(rep.Residual) > 0 {
			t.Errorf("residual %v", rep.Residual)
		}
		return err
	}).WriteTo(context.Background(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
}
