package pdf

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// deepFormsPDF is a page that shows a word in a form forms levels deep, with
// that chain the appearance of an annotation when annotation is set. The
// innermost form draws the outermost again, a cycle no reader follows.
func deepFormsPDF(forms int, annotation bool) []byte {
	page, contents := "/Resources << /XObject << /F 5 0 R >> >>", "/F Do"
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

// TestLimits_TextOfAFormPastMaxFormDepth pins that every call that reads the
// text of a page fails on a form nested past MaxFormDepth, names that limit,
// and reads the form once it is raised to its depth. A form that draws itself
// again, damage and no depth, is passed over.
func TestLimits_TextOfAFormPastMaxFormDepth(t *testing.T) {
	t.Parallel()
	const forms = 12
	nothing := func(_ any, err error) (string, error) { return "", err }
	joined := func(elements []models.TextElement, err error) (string, error) {
		var b strings.Builder
		for _, el := range elements {
			b.WriteString(el.Text)
		}
		return b.String(), err
	}
	for name, tc := range map[string]struct {
		annotation, noText bool
		read               func(ctx context.Context, r *Reader) (string, error)
	}{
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
	} {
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
