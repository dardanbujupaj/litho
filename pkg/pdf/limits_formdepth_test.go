package pdf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// deepFormsPDF is a page that shows a word in a form forms levels deep, with
// that chain the appearance of an annotation when annotation is set. The
// innermost form draws the outermost again, a cycle no reader follows.
func deepFormsPDF(forms int, annotation bool) []byte {
	page, contents := "/Resources << /XObject << /F 5 0 R >> /Font << /T << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >>", "BT /T 12 Tf 100 300 Td (Page) Tj ET /F Do"
	if annotation {
		page, contents = "/Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 600 700] /F 4 /AP << /N 5 0 R >> >>]", ""
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R " + page + " >>",
		streamObj("", []byte(contents)),
	}
	const form = "/Type /XObject /Subtype /Form /BBox [0 0 600 700] /Resources << /XObject << /F %d 0 R >> /Font << /T << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >>"
	for i := 1; i < forms; i++ {
		objs = append(objs, streamObj(fmt.Sprintf(form, 5+i), []byte("/F Do")))
	}
	return limitsPDF(append(objs, streamObj(fmt.Sprintf(form, 5), []byte("BT /T 12 Tf 100 600 Td (DEEP) Tj ET /F Do")))...)
}

// textReading is a call that reads the text of a page.
type textReading struct {
	// annotation is set for a call that reads the text of annotations, and
	// noText for one that returns something other than the text.
	annotation, noText bool
	read               func(ctx context.Context, r *Reader) (string, error)
}

// textReadings is every call that reads the text of a page.
func textReadings() map[string]textReading {
	nothing := func(_ any, err error) (string, error) { return "", err }
	joined := func(elements []models.TextElement, err error) (string, error) {
		var b strings.Builder
		for _, el := range elements {
			b.WriteString(el.Text)
		}
		return b.String(), err
	}
	return map[string]textReading{
		"ExtractText": {read: func(ctx context.Context, r *Reader) (string, error) { return r.ExtractText(ctx, 1) }},
		"ExtractText of an annotation": {annotation: true, read: func(ctx context.Context, r *Reader) (string, error) {
			return r.ExtractText(ctx, 1, WithAnnotationText())
		}},
		"ExtractAllText": {read: func(ctx context.Context, r *Reader) (string, error) { return r.ExtractAllText(ctx) }},
		"ExtractTextByPage": {read: func(ctx context.Context, r *Reader) (string, error) {
			pages, err := r.ExtractTextByPage(ctx)
			if err != nil || len(pages) != 1 {
				return "", fmt.Errorf("%d pages: %w", len(pages), err)
			}
			return pages[0].Text, pages[0].Err
		}},
		"ExtractMarkdown":     {read: func(ctx context.Context, r *Reader) (string, error) { return r.ExtractMarkdown(ctx, nil) }},
		"ExtractTextElements": {read: func(ctx context.Context, r *Reader) (string, error) { return joined(r.ExtractTextElements(ctx, 1)) }},
		"ExtractRedactedText": {read: func(ctx context.Context, r *Reader) (string, error) { return joined(r.ExtractRedactedText(ctx, 1)) }},
		"ExtractTables":       {noText: true, read: func(ctx context.Context, r *Reader) (string, error) { return nothing(r.ExtractTables(ctx, 1)) }},
		"ExtractUnseenText":   {noText: true, read: func(ctx context.Context, r *Reader) (string, error) { return nothing(r.ExtractUnseenText(ctx, 1)) }},
		"CheckTextContrast":   {noText: true, read: func(ctx context.Context, r *Reader) (string, error) { return nothing(r.CheckTextContrast(ctx, 1)) }},
		"GenerateBookmarks": {noText: true, read: func(ctx context.Context, r *Reader) (string, error) {
			return nothing(r.GenerateBookmarks(ctx, BookmarkGenerationOptions{}))
		}},
	}
}

// TestLimits_TextOfAFormPastMaxFormDepth pins that every call that reads the
// text of a page fails on a form nested past MaxFormDepth, names that limit,
// and reads the form once it is raised to its depth. A form that draws itself
// again, damage and no depth, is passed over.
func TestLimits_TextOfAFormPastMaxFormDepth(t *testing.T) {
	t.Parallel()
	const forms = 12
	for name, tc := range textReadings() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := deepFormsPDF(forms, tc.annotation)
			_, err := tc.read(t.Context(), openLimited(t, data, models.Limits{MaxFormDepth: forms - 1}))
			var limit *LimitError
			if !errors.As(err, &limit) || limit.Field != "MaxFormDepth" || !strings.Contains(err.Error(), "MaxFormDepth") {
				t.Errorf("past the limit: %v, want an error naming MaxFormDepth", err)
			}
			if !errors.Is(err, ErrPageContentTooLarge) || !IsInvalidInput(err) {
				t.Errorf("past the limit: %v, want ErrPageContentTooLarge", err)
			}
			text, err := tc.read(t.Context(), openLimited(t, data, models.Limits{MaxFormDepth: forms}))
			if err != nil || !tc.noText && strings.Count(text, "DEEP") != 1 {
				t.Errorf("at the limit: %q, %v, want DEEP once", text, err)
			}
		})
	}
}

// taggedDeepForm writes the page of [deepFormsPDF] through edit, under a
// MaxFormDepth of depth.
func taggedDeepForm(t *testing.T, forms, depth int, edit func(ctx context.Context, w *Writer) error) error {
	t.Helper()
	w := NewWriter(openLimited(t, deepFormsPDF(forms, false), models.Limits{MaxFormDepth: depth}))
	defer w.Close()
	if err := edit(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	return w.WriteTo(t.Context(), io.Discard)
}

// TestLimits_AutoTagOfAFormPastMaxFormDepth pins that the auto-tagging a caller
// asks for fails on a page that draws a form past MaxFormDepth, whose words the
// tree would lack, and that a remediation that tags the page reports the form as
// not checked.
func TestLimits_AutoTagOfAFormPastMaxFormDepth(t *testing.T) {
	t.Parallel()
	const forms = 12
	var report *models.AutoTagReport
	autoTag := func(_ context.Context, w *Writer) error {
		report = w.AutoTag()
		return nil
	}
	err := taggedDeepForm(t, forms, forms-1, autoTag)
	var limit *LimitError
	if !errors.As(err, &limit) || limit.Field != "MaxFormDepth" || !errors.Is(err, ErrPageContentTooLarge) || report.Applied {
		t.Errorf("past the limit: %v, applied %t, want an error naming MaxFormDepth", err, report.Applied)
	}
	if err := taggedDeepForm(t, forms, forms, autoTag); err != nil || !report.Applied || report.Skipped != nil {
		t.Errorf("at the limit: %v, %+v, want a tagged document", err, report)
	}

	var unchecked []models.Unchecked
	err = taggedDeepForm(t, forms, forms-1, func(ctx context.Context, w *Writer) error {
		report, err := w.RemediatePDFUA(ctx, models.PDFUA1)
		if err == nil {
			unchecked = report.Unchecked
		}
		return err
	})
	if err != nil || !slices.ContainsFunc(unchecked, func(u models.Unchecked) bool { return strings.Contains(u.What, "MaxFormDepth") }) {
		t.Errorf("a remediation: %v, unchecked %+v, want the forms told of", err, unchecked)
	}
}
