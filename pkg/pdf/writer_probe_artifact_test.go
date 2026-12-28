package pdf

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gotenberg/litho/pkg/models"
)

// onePageTextPDF is a Letter page drawing content in Helvetica.
func onePageTextPDF(content string) []byte {
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R " +
			"/Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	})
}

// TestProbeIntegrityCountsArtifactText pins that the remediation probe counts
// text marked as an artifact: it is still drawn, so a fix that marks it loses
// nothing.
func TestProbeIntegrityCountsArtifactText(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := onePageTextPDF("/Artifact <</Type /Pagination /Subtype /Footer>> BDC\n" +
		"BT /F1 9 Tf 300 30 Td (Page 1) Tj ET\nEMC\n")
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	snap, err := probeIntegrity(ctx, r, false)
	if err != nil {
		t.Fatalf("probeIntegrity: %v", err)
	}
	if snap.textLen == 0 {
		t.Error("probe counted no text on a page whose only text is a pagination artifact")
	}
}

// TestProbeIntegrityCountsWhiteText pins that the remediation probe counts
// white text apart, shown or not, and leaves out the text of rendering mode 3;
// and that a judged one counts what the default extraction reads.
func TestProbeIntegrityCountsWhiteText(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	r := openLimited(t, whiteTextPDF(), models.Limits{})
	shown, err := r.ExtractText(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := probeIntegrity(ctx, r, false)
	if err != nil {
		t.Fatalf("probeIntegrity: %v", err)
	}
	extra := snap.textLen + snap.whiteLen - utf8.RuneCountInString(shown)
	if n := len("GHOSTED"); extra < n || extra > n+2 {
		t.Errorf("probe counts %d characters more than the text that shows, want the %d of GHOSTED and its line break", extra, n)
	}
	if snap.whiteLen < len("GHOSTED") {
		t.Errorf("%d white characters counted apart, want GHOSTED among them", snap.whiteLen)
	}
	judged, err := probeIntegrityText(ctx, r, probeMode{judged: true})
	if err != nil {
		t.Fatalf("probeIntegrityText: %v", err)
	}
	if n := utf8.RuneCountInString(shown); judged.textLen != n || judged.whiteLen != 0 {
		t.Errorf("judged probe counts %d characters and %d white, want the %d that show", judged.textLen, judged.whiteLen, n)
	}
}

// TestRemediate_KeepsWhiteTextShown checks that the aggressive clamp of
// numbers past the PDF/A-1 limit is rolled back when it takes away the band
// white text shows against, and when it takes a line off a page whose hidden
// white text is most of its characters.
func TestRemediate_KeepsWhiteTextShown(t *testing.T) {
	t.Parallel()
	body := "BT 0 g /F1 12 Tf 72 500 Td (BODY) Tj ET\n"
	hidden := "BT 1 g /F1 6 Tf 72 300 Td (" + strings.Repeat("ghost ", 170) + ") Tj ET\n"
	for name, tc := range map[string]struct {
		content string
		want    []string
	}{
		"band": {
			"q 0.001 0 0 0.001 0 0 cm 0 0 0.5 rg 50000.5 690000.5 400000.5 30000.5 re f Q\n" +
				"BT 1 g /F1 12 Tf 72 700 Td (HEADING) Tj ET\n" + body,
			[]string{"HEADING", "BODY"},
		},
		"line": {
			hidden + "q 0.001 0 0 0.001 0 0 cm BT 0 g /F1 12000.5 Tf 1 0 0 1 72000.5 690000.5 Tm (LINE) Tj ET Q\n" + body,
			[]string{"LINE", "BODY"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			data := onePageTextPDF(tc.content)
			r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			w := NewWriter(r)
			defer w.Close()
			var out bytes.Buffer
			if _, err := w.RemediatePDFA(ctx, models.PDFA1b, WithAggressiveFixes()); err != nil {
				t.Fatal(err)
			}
			if err := w.WriteTo(ctx, &out); err != nil {
				t.Fatal(err)
			}
			got, err := openBytes(t, out.Bytes()).ExtractText(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("text %q, want %q kept", got, want)
				}
			}
		})
	}
}

// TestProbeIntegrityStructureTextLeavesPlainArtifacts pins the measure of the
// text a reader of the structure is given: a pagination artifact counts, as
// furniture a reader skips by design, and a plain artifact does not, since
// assistive technology never reads it.
func TestProbeIntegrityStructureTextLeavesPlainArtifacts(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := onePageTextPDF("/P <</MCID 0>> BDC BT /F1 12 Tf 72 500 Td (Tagged) Tj ET EMC\n" +
		"/Artifact <</Type /Pagination /Subtype /Footer>> BDC BT /F1 9 Tf 300 30 Td (Page 1) Tj ET EMC\n" +
		"/Artifact BMC BT /F1 12 Tf 72 400 Td (Hidden body) Tj ET EMC\n")
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	snap, err := probeIntegrity(ctx, r, true)
	if err != nil {
		t.Fatalf("probeIntegrity: %v", err)
	}
	if len(snap.pageTree) != 1 || len(snap.pageText) != 1 {
		t.Fatalf("pageTree = %v, pageText = %v, want one page each", snap.pageTree, snap.pageText)
	}
	tagged, footer, hidden := len("Tagged"), len("Page 1"), len("Hidden body")
	if got := snap.pageTree[0]; got < tagged+footer || got >= tagged+footer+hidden {
		t.Errorf("structure text = %d characters, want the tagged text and the footer, %d or so, without the plain artifact", got, tagged+footer)
	}
	if got := snap.pageText[0]; got < tagged+footer+hidden {
		t.Errorf("text = %d characters, want every artifact counted, at least %d", got, tagged+footer+hidden)
	}
}
