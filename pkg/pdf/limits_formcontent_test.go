package pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// repeatedFormsPDF is a page of two columns of words that draws levels forms,
// each drawing the next ten times, the last one a word: 10^levels words in a
// file of a few kilobytes. With annotation set the first form is the appearance
// of an annotation instead.
func repeatedFormsPDF(levels int, annotation bool) []byte {
	const font = "/Font << /T 5 0 R >>"
	words := ""
	for y := 700; y > 600; y -= 20 {
		words += fmt.Sprintf("BT /T 12 Tf 50 %d Td (A line of words in the left column) Tj ET BT /T 12 Tf 350 %d Td (A line of words in the right one) Tj ET ", y, y)
	}
	do, annots := strings.Repeat("/F Do ", 10), ""
	page := words + do
	if annotation {
		page, annots = words, "/Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 600 700] /F 4 /AP << /N 6 0 R >> >>]"
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /XObject << /F 6 0 R >> " + font + " >> " + annots + " >>",
		streamObj("", []byte(page)),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	for i := 1; i < levels; i++ {
		objs = append(objs, streamObj(fmt.Sprintf("/Type /XObject /Subtype /Form /BBox [0 0 600 700] /Resources << /XObject << /F %d 0 R >> >>", 6+i), []byte(do)))
	}
	return limitsPDF(append(objs, streamObj("/Type /XObject /Subtype /Form /BBox [0 0 600 700] /Resources << "+font+" >>", []byte("BT /T 12 Tf 100 500 Td (DEEP) Tj ET")))...)
}

// repeatedFormsBudget is a MaxStreamBytes whose quarter holds three levels of
// [repeatedFormsPDF] and not four.
const repeatedFormsBudget = 4 * 200_000

// wantFormContentRefusal checks that err tells a page whose forms repeat past
// MaxStreamBytes.
func wantFormContentRefusal(t *testing.T, err error) {
	t.Helper()
	var limit *LimitError
	if !errors.As(err, &limit) || limit.Field != "MaxStreamBytes" || !strings.Contains(err.Error(), "MaxStreamBytes") {
		t.Errorf("past the limit: %v, want an error naming MaxStreamBytes", err)
	}
	if !errors.Is(err, ErrPageContentTooLarge) || !IsInvalidInput(err) {
		t.Errorf("past the limit: %v, want ErrPageContentTooLarge", err)
	}
}

// TestLimits_TextOfRepeatedForms pins that every call that reads the text of a
// page fails, with no text, on forms that draw each other more times than
// MaxStreamBytes allows, names that limit, and reads them under it.
func TestLimits_TextOfRepeatedForms(t *testing.T) {
	t.Parallel()
	limit := models.Limits{MaxStreamBytes: repeatedFormsBudget}
	for name, tc := range textReadings() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			levels := 4
			if tc.annotation {
				levels = 5
			}
			text, err := tc.read(t.Context(), openLimited(t, repeatedFormsPDF(levels, tc.annotation), limit))
			wantFormContentRefusal(t, err)
			if text != "" {
				t.Errorf("past the limit: %d bytes of text, want none", len(text))
			}
			text, err = tc.read(t.Context(), openLimited(t, repeatedFormsPDF(levels-2, tc.annotation), limit))
			if err != nil || !tc.noText && !strings.Contains(text, "DEEP") {
				t.Errorf("under the limit: %q, %v, want DEEP", text, err)
			}
		})
	}
}

// TestLimits_EditsOfRepeatedForms pins that the edits a caller asks for that
// read the text of a page fail on forms that draw each other more times than
// MaxStreamBytes allows, and that a remediation, which tags what it reads, goes
// on.
func TestLimits_EditsOfRepeatedForms(t *testing.T) {
	t.Parallel()
	write := func(t *testing.T, levels int, edit func(ctx context.Context, w *Writer) error) error {
		t.Helper()
		w := NewWriter(openLimited(t, repeatedFormsPDF(levels, false), models.Limits{MaxStreamBytes: repeatedFormsBudget}))
		defer w.Close()
		if err := edit(t.Context(), w); err != nil {
			return err
		}
		return w.WriteTo(t.Context(), io.Discard)
	}
	for name, edit := range map[string]func(ctx context.Context, w *Writer) error{
		"AutoTag": func(_ context.Context, w *Writer) error { w.AutoTag(); return nil },
		"Redact": func(ctx context.Context, w *Writer) error {
			_, err := w.Redact(ctx, []models.RedactRegion{{Page: 1, Rect: [4]float64{40, 690, 300, 720}}})
			return err
		},
		"FlattenTransparency": func(ctx context.Context, w *Writer) error { _, err := w.FlattenTransparency(ctx); return err },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wantFormContentRefusal(t, write(t, 4, edit))
			if err := write(t, 2, edit); err != nil {
				t.Errorf("under the limit: %v", err)
			}
		})
	}
	if err := write(t, 4, func(ctx context.Context, w *Writer) error {
		_, err := w.RemediatePDFUA(ctx, models.PDFUA1)
		return err
	}); err != nil {
		t.Errorf("a remediation: %v", err)
	}
}

// TestLimits_TableOfManyCells pins that a table whose lines part the page into
// more cells than MaxStreamBytes allows is refused with an error naming it.
func TestLimits_TableOfManyCells(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for i := range 2100 {
		fmt.Fprintf(&b, "0 %d m 9 %d l S %d 0 m %d 9 l S\n", 4*i, 4*i, 4*i, 4*i)
	}
	b.WriteString("BT /F1 1 Tf 1 1 Td (a) Tj 20 0 Td (b) Tj 0 20 Td (c) Tj 20 0 Td (d) Tj ET")
	r := openLimited(t, limitsPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		streamObj("", []byte(b.String())),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	), models.Limits{})
	defer func() { _ = r.Close() }()
	tables, err := r.ExtractTables(t.Context(), 1)
	if len(tables) != 0 {
		t.Errorf("%d tables, want none", len(tables))
	}
	wantFormContentRefusal(t, err)
}
