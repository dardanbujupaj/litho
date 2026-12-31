package compliance

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/fieldname"
	"github.com/gotenberg/litho/pkg/models"
)

// validateUnchecked validates data at PDF/A-2b under lim, once without a
// ledger and once with one, and returns the violations of both runs and the
// ledger's entries.
func validateUnchecked(t *testing.T, data []byte, lim models.Limits) (plain, ledgered []string, unchecked []models.Unchecked) {
	t.Helper()
	run := func(ctx context.Context) []string {
		doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil, document.WithLimits(lim))
		if err != nil {
			t.Fatalf("NewDocument: %v", err)
		}
		errs, err := ValidatePDFA(ctx, doc, models.PDFA2b)
		if err != nil {
			t.Fatalf("ValidatePDFA: %v", err)
		}
		var out []string
		for _, e := range errs {
			out = append(out, e.Error())
		}
		slices.Sort(out)
		return out
	}
	plain = run(context.Background())
	ctx, entries := WithUncheckedLedger(context.Background())
	ledgered = run(ctx)
	return plain, ledgered, entries()
}

// TestUncheckedLedger_NamesWhatALimitStopped pins that a validation run
// notes what a limit kept it from checking, with the limit, and that noting
// it changes no violation.
func TestUncheckedLedger_NamesWhatALimitStopped(t *testing.T) {
	t.Parallel()
	nested := cyclePDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Resources << /XObject << /F0 5 0 R >> >> /Contents 4 0 R >>",
		"<< /Length 7 >>\nstream\n/F0 Do\n\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 200 100] /Resources << /XObject << /F1 6 0 R >> >> /Length 7 >>\nstream\n/F1 Do\n\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 200 100] /Resources << >> /Length 22 >>\nstream\n1 0 0 rg 0 0 5 5 re f\n\nendstream",
	)
	const depth = document.MaxPageTreeDepth + 2
	deep := []string{"<< /Type /Catalog /Pages 2 0 R >>"}
	for i := range depth {
		deep = append(deep, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", 3+i))
	}
	deep = append(deep, fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 200 100] >>", 1+depth))
	fields := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Annots [4 0 R] >>",
		"<< /Type /Annot /Subtype /Widget /F 4 /Rect [0 0 9 9] /Parent 6 0 R /AP << /N << /On 5 0 R >> >> >>",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 9 9] /Length 0 >>\nstream\n\nendstream",
	}
	for i := range fieldname.MaxTreeDepth + 1 {
		fields = append(fields, fmt.Sprintf("<< /T (a) /Parent %d 0 R >>", 7+i))
	}
	fields = append(fields, "<< /T (a) /FT /Btn >>")
	space := "/DeviceGray"
	for range maxColorSpaceNesting + 2 {
		space = "[/Indexed " + space + " 0 <00>]"
	}
	spaces := cyclePDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Resources << /ColorSpace << /C "+space+" >> >> /Contents 4 0 R >>",
		"<< /Length 24 >>\nstream\n/C cs 0 sc 0 0 5 5 re f\n\nendstream",
	)
	for _, tc := range []struct {
		name  string
		data  []byte
		lim   models.Limits
		wants string
	}{
		{"a form past MaxFormDepth", nested, models.Limits{MaxFormDepth: 1}, "forms nested deeper than MaxFormDepth (1) not checked"},
		{"a page past the page tree depth", cyclePDF(deep...), models.Limits{}, "pages deeper than 256 levels in the page tree not checked"},
		{"a widget past the form's depth", cyclePDF(fields...), models.Limits{}, "appearances of widgets more than 64 fields deep not checked"},
		{"a color space past the nesting read", spaces, models.Limits{}, "color spaces nested more than 8 levels deep not checked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			plain, ledgered, unchecked := validateUnchecked(t, tc.data, tc.lim)
			if !slices.Equal(plain, ledgered) {
				t.Errorf("the ledger moved the violations:\n%s\nagainst\n%s", strings.Join(ledgered, "\n"), strings.Join(plain, "\n"))
			}
			if !slices.ContainsFunc(unchecked, func(u models.Unchecked) bool { return u.What == tc.wants && u.Count > 0 }) {
				t.Errorf("unchecked %+v, want %q", unchecked, tc.wants)
			}
		})
	}
	_, _, none := validateUnchecked(t, cyclePDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] >>",
	), models.Limits{})
	if len(none) != 0 {
		t.Errorf("a document within every limit: unchecked %+v", none)
	}
}
