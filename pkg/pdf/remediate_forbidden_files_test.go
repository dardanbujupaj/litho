package pdf

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/models"
)

// iconPDF builds a one-page document whose FileAttachment annotation embeds
// notes.txt. The icon draws a sentence and the page itself draws nothing, so
// the icon holds all the page shows.
func iconPDF() []byte {
	return buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [9 0 R] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R 9 0 R] >>",
		"<< /Type /Annot /Subtype /FileAttachment /Rect [10 10 210 40] /F 4 /Contents (notes) /FS 5 0 R /AP << /N 7 0 R >> >>",
		"<< /Type /Filespec /F (notes.txt) /UF (notes.txt) /EF << /F 6 0 R >> >>",
		"<< /Type /EmbeddedFile /Subtype /text#2Fplain /Length 12 >>\nstream\nsecret notes\nendstream",
		"<< /Type /XObject /Subtype /Form /BBox [0 0 200 30] /Resources << /Font << /F1 8 0 R >> >> /Length 63 >>\nstream\nBT /F1 12 Tf 5 5 Td (The attached notes are behind here) Tj ET \nendstream",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /FT /Sig /T (Approval) /Type /Annot /Subtype /Widget /Rect [0 0 0 0] /F 4 /P 3 0 R >>",
	})
}

// attachedNames returns the names of the files data attaches.
func attachedNames(t *testing.T, data []byte) []string {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	files, err := r.EmbeddedFiles(ctx)
	if err != nil {
		t.Fatalf("EmbeddedFiles: %v", err)
	}
	var names []string
	for _, f := range files {
		names = append(names, f.Name)
	}
	return names
}

// editToBytes writes src with edit applied.
func editToBytes(t *testing.T, src []byte, edit func(context.Context, *Writer) error, opts ...WriteOption) []byte {
	t.Helper()
	ctx := context.Background()
	r, err := Open(ctx, bytes.NewReader(src), int64(len(src)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	w := NewWriter(r, opts...)
	defer w.Close()
	if err := edit(ctx, w); err != nil {
		t.Fatalf("edit: %v", err)
	}
	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}
	return out.Bytes()
}

// removedFileNames returns the names of the attached files report removed.
func removedFileNames(report *models.RemediationReport) []string {
	var names []string
	for _, line := range report.Fixed {
		if rest, ok := strings.CutPrefix(line, `removed attached file "`); ok {
			name, _, _ := strings.Cut(rest, `"`)
			names = append(names, name)
		}
	}
	return names
}

// remediateFilesStage returns the edit that remediates to profile, and checks
// that its report names each of removed and that no embedded-file rule is left.
func remediateFilesStage(t *testing.T, profile models.PDFAProfile, removed []string, opts ...RemediateOption) func(context.Context, *Writer) error {
	return func(ctx context.Context, w *Writer) error {
		report, err := w.RemediatePDFA(ctx, profile, opts...)
		if err != nil {
			return err
		}
		if named := removedFileNames(report); !slices.Equal(named, removed) {
			t.Errorf("the report names %q, want %q", named, removed)
		}
		for _, v := range report.ResidualViolations() {
			if strings.Contains(v.Message, "embedded file") || strings.Contains(v.Message, "EF key") {
				t.Errorf("residual: %v", v)
			}
		}
		return nil
	}
}

// TestRemediatePDFA_ForbiddenFilesOfASignedDocument pins how the removal of a
// forbidden file meets a signature. The output is an incremental update, which
// presents no file while the signed revision, bytes and signature, stays as it
// was, the file still in it. A caller who gives the signature up gets a full
// rewrite with no trace of the file.
func TestRemediatePDFA_ForbiddenFilesOfASignedDocument(t *testing.T) {
	t.Parallel()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pki := newTestPKI(t, key)
	signer, err := NewSigner(pki.leaf, key)
	if err != nil {
		t.Fatal(err)
	}
	src := signWith(t, iconPDF(), signer, WithSignatureField("Approval"))
	stage := remediateFilesStage(t, models.PDFA2b, []string{"notes.txt"})

	out := editToBytes(t, src, stage)
	if !bytes.HasPrefix(out, src) {
		t.Error("the signed revision was rewritten")
	}
	verifyOne(t, out, pki, 1)
	if names := attachedNames(t, out); len(names) != 0 {
		t.Errorf("the output attaches %q, want nothing", names)
	}

	unsigned := editToBytes(t, src, stage, WithFullRewrite(), WithSignatureRemoval())
	if bytes.Contains(unsigned, []byte("/EmbeddedFile")) {
		t.Error("the full rewrite still holds the file")
	}
}

// TestRemediatePDFA_JudgesFilesAddedBeforeIt pins that a file an earlier edit
// attached is judged like one the source held, whatever ran the remediation:
// a Writer, a pipeline, a merge, a conversion. PDF/A-2 keeps the PDF/A file
// and drops the text one, and PDF/A-3 keeps both.
func TestRemediatePDFA_JudgesFilesAddedBeforeIt(t *testing.T) {
	t.Parallel()

	page := buildPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
	})
	conforming := editToBytes(t, page, remediateFilesStage(t, models.PDFA2b, nil))
	attach := func(_ context.Context, w *Writer) error {
		w.AddAttachment("data.csv", []byte("a,b"), "text/csv")
		w.AddAttachment("annex.pdf", conforming, "application/pdf")
		return nil
	}
	open := func(t *testing.T) *Reader {
		r, err := Open(context.Background(), bytes.NewReader(page), int64(len(page)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() }) // Best-effort: an in-memory reader.
		return r
	}
	run := func(t *testing.T, p *Pipeline) []byte {
		var out bytes.Buffer
		if _, err := p.WriteTo(context.Background(), &out); err != nil {
			t.Fatalf("pipeline: %v", err)
		}
		return out.Bytes()
	}

	type edit = func(context.Context, *Writer) error
	for door, write := range map[string]func(t *testing.T, remediate edit) []byte{
		"writer": func(t *testing.T, remediate edit) []byte {
			return editToBytes(t, page, func(ctx context.Context, w *Writer) error {
				if err := attach(ctx, w); err != nil {
					return err
				}
				return remediate(ctx, w)
			})
		},
		"pipeline": func(t *testing.T, remediate edit) []byte {
			return run(t, NewPipeline().Open(open(t)).Apply(attach).Apply(remediate))
		},
		"merge": func(t *testing.T, remediate edit) []byte {
			withFiles := editToBytes(t, page, attach)
			r, err := Open(context.Background(), bytes.NewReader(withFiles), int64(len(withFiles)))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer r.Close()
			return run(t, NewPipeline().Open(open(t)).Merge([]*Reader{r}).Apply(remediate))
		},
		"conversion": func(t *testing.T, remediate edit) []byte {
			return run(t, mergedText(t, "hello").Apply(attach).Apply(remediate))
		},
	} {
		for profile, want := range map[models.PDFAProfile]struct{ removed, kept []string }{
			models.PDFA1b: {removed: []string{"annex.pdf", "data.csv"}},
			models.PDFA2b: {removed: []string{"data.csv"}, kept: []string{"annex.pdf"}},
			models.PDFA4:  {removed: []string{"data.csv"}, kept: []string{"annex.pdf"}},
			models.PDFA3b: {kept: []string{"annex.pdf", "data.csv"}},
			models.PDFA4f: {kept: []string{"annex.pdf", "data.csv"}},
		} {
			t.Run(door+" "+string(profile), func(t *testing.T) {
				t.Parallel()
				var report []string
				out := write(t, func(ctx context.Context, w *Writer) error {
					rep, err := w.RemediatePDFA(ctx, profile)
					if err != nil {
						return err
					}
					report = removedFileNames(rep)
					return nil
				})
				slices.Sort(report)
				if !slices.Equal(report, want.removed) {
					t.Errorf("the report names %q, want %q", report, want.removed)
				}
				names := attachedNames(t, out)
				slices.Sort(names)
				if !slices.Equal(names, want.kept) {
					t.Errorf("the output attaches %q, want %q", names, want.kept)
				}
			})
		}
	}
}

// TestRemediate_AccessibilityKeepsFiles pins that the PDF/UA and WTPDF
// standards, which forbid no attached file, remove none, and that a pair of
// PDF/A and PDF/UA profiles follows the PDF/A one.
func TestRemediate_AccessibilityKeepsFiles(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		edit func(context.Context, *Writer) error
		want []string
	}{
		"PDF/UA-1": {func(ctx context.Context, w *Writer) error {
			_, err := w.RemediatePDFUA(ctx, models.PDFUA1)
			return err
		}, []string{"notes.txt"}},
		"PDF/UA-2": {func(ctx context.Context, w *Writer) error {
			_, err := w.RemediatePDFUA(ctx, models.PDFUA2)
			return err
		}, []string{"notes.txt"}},
		"WTPDF": {func(ctx context.Context, w *Writer) error {
			_, err := w.RemediateWTPDF(ctx, models.WTPDF1Accessibility)
			return err
		}, []string{"notes.txt"}},
		"PDF/A-3a and PDF/UA-1": {remediateFilesStage(t, models.PDFA3a, nil, WithPDFUA(models.PDFUA1)), []string{"notes.txt"}},
		"PDF/A-2a and PDF/UA-1": {remediateFilesStage(t, models.PDFA2a, []string{"notes.txt"}, WithPDFUA(models.PDFUA1)), nil},
		"PDF/A-4 and PDF/UA-2":  {remediateFilesStage(t, models.PDFA4, []string{"notes.txt"}, WithPDFUA(models.PDFUA2)), nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := attachedNames(t, editToBytes(t, iconPDF(), tc.edit)); !slices.Equal(got, tc.want) {
				t.Errorf("the output attaches %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRemediatePDFA_RollbackKeepsFilesRemoved pins that the integrity probe
// neither refuses the removal of an icon that draws all its page shows, nor
// brings a file back when it rolls the content repairs back.
func TestRemediatePDFA_RollbackKeepsFilesRemoved(t *testing.T) {
	t.Parallel()

	src := editToBytes(t, pages12PDF(), func(_ context.Context, w *Writer) error {
		w.AddAttachment("data.csv", []byte("a,b"), "text/csv")
		return nil
	})
	out := editToBytes(t, src, func(ctx context.Context, w *Writer) error {
		report, err := w.RemediatePDFA(ctx, models.PDFA4, WithAggressiveFixes(), WithRegressionTolerance(strictTextTolerance))
		if err == nil && len(report.RolledBack) == 0 {
			t.Error("precondition: nothing was rolled back")
		}
		return err
	})
	if names := attachedNames(t, out); len(names) != 0 {
		t.Errorf("the output attaches %q, want nothing", names)
	}

	strict := remediateFilesStage(t, models.PDFA2b, []string{"notes.txt"}, WithRegressionTolerance(strictTextTolerance))
	if names := attachedNames(t, editToBytes(t, iconPDF(), strict)); len(names) != 0 {
		t.Errorf("the output attaches %q, want nothing", names)
	}
}
