package remediation

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/compliance"
	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/mutations"
	"github.com/gotenberg/litho/pkg/models"
)

// textFile is the body of an embedded file that is no PDF.
const textFile = "<< /Type /EmbeddedFile /Subtype /text#2Fplain /Length 3 >>\nstream\nabc\nendstream"

// attachedPDF builds a one-page document whose catalog and page hold the given
// extra entries. Object 4 is a file specification embedding object 5, a text
// file named a.txt, and extra objects start at 6.
func attachedPDF(catalog, page string, extra ...string) []byte {
	return buildStructPDF(append([]string{
		"<< /Type /Catalog /Pages 2 0 R " + catalog + " >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] " + page + " >>",
		"<< /Type /Filespec /F (a.txt) /UF (a.txt) /AFRelationship /Data /EF << /F 5 0 R >> >>",
		textFile,
	}, extra...)...)
}

// remediated is the output of a remediation, and its report.
type remediated struct {
	doc    *document.Document
	report *Report
	raw    string
}

// remediateFiles remediates data at profile in default mode, writes it in full
// and reopens it.
func remediateFiles(t *testing.T, data []byte, profile models.PDFAProfile) remediated {
	t.Helper()

	ctx := context.Background()
	doc, alloc := newTestDoc(t, data)
	report, err := RemediatePDFA(ctx, doc, alloc, profile, Options{PreserveContent: true})
	if err != nil {
		t.Fatalf("RemediatePDFA: %v", err)
	}
	var out bytes.Buffer
	if err := mutations.FullRewrite(ctx, &out, mutations.FullRewriteConfig{Doc: doc, Overrides: alloc.Pending()}); err != nil {
		t.Fatalf("FullRewrite: %v", err)
	}
	reread, err := document.NewDocument(ctx, bytes.NewReader(out.Bytes()), int64(out.Len()), nil)
	if err != nil {
		t.Fatalf("reopening the output: %v", err)
	}
	return remediated{doc: reread, report: report, raw: out.String()}
}

// forbiddenFileFindings counts the violations of doc [matchForbiddenFiles]
// claims.
func forbiddenFileFindings(t *testing.T, doc *document.Document, profile models.PDFAProfile) int {
	t.Helper()

	errs, err := compliance.ValidatePDFA(context.Background(), doc, profile)
	if err != nil {
		t.Fatalf("ValidatePDFA: %v", err)
	}
	n := 0
	for _, v := range toViolations(errs) {
		if matchForbiddenFiles(v) {
			n++
		}
	}
	return n
}

// catalogOf returns the catalog of doc.
func catalogOf(t *testing.T, doc *document.Document) ast.PdfDict {
	t.Helper()

	catalog, err := document.ResolveCatalog(context.Background(), doc)
	if err != nil {
		t.Fatalf("ResolveCatalog: %v", err)
	}
	return catalog.Dict
}

// TestRemediatePDFA_RemovesForbiddenFiles pins that a default remediation
// removes an attached file the profile forbids from every place that can hold
// one, with nothing left naming it, and that its report names the file, its
// size and the rule.
func TestRemediatePDFA_RemovesForbiddenFiles(t *testing.T) {
	t.Parallel()

	const (
		inlineSpec = "<< /Type /Filespec /F (a.txt) /UF (a.txt) /AFRelationship /Data /EF << /F 5 0 R >> >>"
		link       = "/Type /Annot /Subtype /Link /Rect [0 0 9 9] /F 4 /Border [0 0 0]"
		icon       = "/Type /Annot /Subtype /FileAttachment /Rect [0 0 9 9] /F 4"
	)
	places := map[string][]byte{
		"name tree":                  attachedPDF("/Names << /EmbeddedFiles << /Names [(a.txt) 4 0 R] >> >>", ""),
		"name tree, indirect":        attachedPDF("/Names 6 0 R", "", "<< /EmbeddedFiles 7 0 R >>", "<< /Kids [8 0 R] >>", "<< /Limits [(a.txt) (a.txt)] /Names 9 0 R >>", "[(a.txt) "+inlineSpec+"]"),
		"catalog /AF":                attachedPDF("/AF [4 0 R]", ""),
		"catalog /AF, indirect":      attachedPDF("/AF 6 0 R", "", "[4 0 R]"),
		"catalog /AF, inline spec":   attachedPDF("/AF ["+inlineSpec+"]", ""),
		"page /AF":                   attachedPDF("", "/AF [4 0 R]"),
		"annotation /AF":             attachedPDF("", "/Annots [6 0 R]", "<< "+link+" /AF [4 0 R] >>"),
		"inline annotation /AF":      attachedPDF("", "/Annots [<< "+link+" /AF [4 0 R] >>]"),
		"structure element /AF":      attachedPDF("/StructTreeRoot 6 0 R", "", "<< /Type /StructTreeRoot /K 7 0 R >>", "<< /Type /StructElem /S /P /P 6 0 R /AF [4 0 R] >>"),
		"XObject /AF":                attachedPDF("", "/Resources << /XObject << /Im 6 0 R >> >>", "<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /AF [4 0 R] /Length 1 >>\nstream\n\x00\nendstream"),
		"FileAttachment":             attachedPDF("", "/Annots [6 0 R]", "<< "+icon+" /FS 4 0 R >>"),
		"FileAttachment, inline /FS": attachedPDF("", "/Annots [6 0 R]", "<< "+icon+" /FS "+inlineSpec+" >>"),
		"FileAttachment, all inline": attachedPDF("", "/Annots [<< "+icon+" /FS "+inlineSpec+" >>]"),
		"portfolio":                  attachedPDF("/Names << /EmbeddedFiles << /Names [(a.txt) 4 0 R] >> >> /Collection << /Type /Collection /View /D /D (a.txt) >>", ""),
		"Screen rendition": attachedPDF("", "/Annots [6 0 R]",
			"<< /Type /Annot /Subtype /Screen /Rect [0 0 9 9] /F 4 /A << /S /Rendition /R << /S /MR /C << /S /MCD /D "+inlineSpec+" >> >> >> >>"),
		"RichMedia": attachedPDF("", "/Annots [6 0 R]",
			"<< /Type /Annot /Subtype /RichMedia /Rect [0 0 9 9] /F 4 /RichMediaContent << /Assets << /Names [(a.txt) 4 0 R] >> >> >>"),
	}
	for name, data := range places {
		for profile, rule := range map[models.PDFAProfile]string{
			models.PDFA1b: "ISO 19005-1, 6.1.11 t1: A file specification dictionary contains the EF key",
			models.PDFA2b: "ISO 19005-2, 6.8 t5: An embedded file does not comply to either ISO 19005-1 or ISO 19005-2",
			models.PDFA4:  "ISO 19005-4, 6.9 t3: An embedded file does not comply to either ISO 19005-1, ISO 19005-2 or ISO 19005-4",
		} {
			t.Run(name+" "+string(profile), func(t *testing.T) {
				t.Parallel()

				src, _ := newTestDoc(t, data)
				if forbiddenFileFindings(t, src, profile) == 0 {
					t.Fatal("precondition: the source holds no forbidden file")
				}
				got := remediateFiles(t, data, profile)
				if n := forbiddenFileFindings(t, got.doc, profile); n != 0 {
					t.Errorf("the output still fails %d embedded-file rules", n)
				}
				for _, left := range []string{"/EmbeddedFile", "/EF", "/AF ", "/AF[", "/FileAttachment", "/Collection"} {
					if strings.Contains(got.raw, left) {
						t.Errorf("the output still holds %s", left)
					}
				}
				named := slices.DeleteFunc(slices.Clone(got.report.Fixed), func(s string) bool { return !strings.HasPrefix(s, "removed attached file ") })
				if len(named) != 1 || !strings.HasPrefix(named[0], `removed attached file "a.txt" (object `) || !strings.HasSuffix(named[0], ", 3 bytes): "+rule) {
					t.Errorf("the report names %q, want one line with a.txt, 3 bytes and %q", named, rule)
				}
				iconGone := slices.ContainsFunc(got.report.Fixed, func(s string) bool {
					return s == "removed FileAttachment annotation of a removed file from page 1"
				})
				if want := strings.HasPrefix(name, "FileAttachment"); iconGone != want {
					t.Errorf("the report names the removed icon: %v, want %v: %q", iconGone, want, got.report.Fixed)
				}
			})
		}
	}
}

// TestRemediatePDFA_KeepsPermittedFiles pins that a profile keeps the files it
// permits: any at PDF/A-3, PDF/A-4e and PDF/A-4f.
func TestRemediatePDFA_KeepsPermittedFiles(t *testing.T) {
	t.Parallel()

	data := attachedPDF("/AF [4 0 R] /Names << /EmbeddedFiles << /Names [(a.txt) 4 0 R] >> >> /Collection << /Type /Collection >>", "")
	for _, profile := range []models.PDFAProfile{models.PDFA3b, models.PDFA4e, models.PDFA4f} {
		t.Run(string(profile), func(t *testing.T) {
			t.Parallel()

			got := remediateFiles(t, data, profile)
			for _, kept := range []string{"/EmbeddedFiles", "/EF", "/AF", "/Collection", "abc"} {
				if !strings.Contains(got.raw, kept) {
					t.Errorf("the output lost %s", kept)
				}
			}
			if slices.ContainsFunc(got.report.Fixed, func(s string) bool { return strings.Contains(s, "removed attached file") }) {
				t.Errorf("the report names a removed file: %q", got.report.Fixed)
			}
		})
	}
}

// TestFixForbiddenFiles_RemovesOnlyTheNamedFile pins that a file no violation
// names keeps every reference to it while its neighbour goes: the tree entry,
// the /AF entry, the annotation and the portfolio stay for it. The portfolio
// loses /D, which names the removed file.
func TestFixForbiddenFiles_RemovesOnlyTheNamedFile(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	doc, alloc := newTestDoc(t, attachedPDF(
		"/AF [4 0 R 6 0 R] /Names << /EmbeddedFiles 9 0 R >> /Collection << /Type /Collection /D (a.txt) >>",
		"/Annots [7 0 R 8 0 R 10 0 R 11 0 R 12 0 R]",
		"<< /Type /Filespec /F (b.pdf) /UF (b.pdf) /EF << /F 5 0 R >> >>",
		"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 9 9] /FS 4 0 R /Popup 10 0 R >>",
		"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 9 9] /FS 6 0 R >>",
		"<< /Names [(a.txt) 4 0 R (b.pdf) 6 0 R] >>",
		"<< /Type /Annot /Subtype /Popup /Rect [0 0 9 9] /Parent 7 0 R >>",
		"<< /Type /Annot /Subtype /Text /Rect [0 0 9 9] /IRT 7 0 R >>",
		"<< /Type /Annot /Subtype /FileAttachment /Rect [0 0 9 9] /FS << /Type /Filespec /F (outside.txt) >> >>",
	))
	vs := []compliance.Violation{{Rule: compliance.Rule_19005_2_6_8_t05, Context: "object 4: embedded file is not a PDF document"}}
	fixes, err := fixForbiddenFiles(ctx, alloc, doc, Options{PreserveContent: true}, vs, "PDF/A-2b")
	if err != nil {
		t.Fatalf("fixForbiddenFiles: %v", err)
	}

	if _, touched := alloc.Pending()[6]; touched {
		t.Error("the specification no violation names was rewritten")
	}
	if spec := pendingDict(t, alloc, 4); spec["EF"] != nil || spec["F"] == nil {
		t.Errorf("the named specification is %v, want /F without /EF", spec)
	}
	b := ast.PdfIndirectRef{ObjectNum: 6}
	catalog := pendingDict(t, alloc, 1)
	if af, _ := catalog["AF"].(ast.PdfArray); !slices.Equal(af, ast.PdfArray{b}) {
		t.Errorf("/AF = %v, want [6 0 R]", catalog["AF"])
	}
	if tree := pendingDict(t, alloc, 9)["Names"].(ast.PdfArray); len(tree) != 2 || tree[1] != ast.PdfObject(b) {
		t.Errorf("the name tree is %v, want b.pdf alone", tree)
	}
	if collection, ok := catalog["Collection"].(ast.PdfDict); !ok || collection["D"] != nil {
		t.Errorf("/Collection = %v, want it without /D", catalog["Collection"])
	}
	if got, want := liveAnnotNums(t, alloc, doc, 3), []int{8, 12}; !slices.Equal(got, want) {
		t.Errorf("/Annots = %v, want %v", got, want)
	}
	for _, n := range []int{7, 10, 11} {
		assertNulled(t, alloc, n)
	}
	if want := []string{
		`removed attached file "a.txt" (object 4, 3 bytes): ISO 19005-2, 6.8 t5: An embedded file does not comply to either ISO 19005-1 or ISO 19005-2`,
		"removed FileAttachment annotation of a removed file from page 1",
		"removed Popup annotation of a removed annotation from page 1",
		"removed Text annotation in reply to a removed annotation from page 1",
	}; !slices.Equal(fixes, want) {
		t.Errorf("fixes = %q\nwant    %q", fixes, want)
	}
}

// TestFixForbiddenFiles_NamesUntypedTreeEntries pins that a file the PDF/A-1
// tree takes with it is named even when no file specification rule named it:
// an inline value without /Type is no specification to the validator.
func TestFixForbiddenFiles_NamesUntypedTreeEntries(t *testing.T) {
	t.Parallel()

	got := remediateFiles(t, attachedPDF("/Names << /EmbeddedFiles << /Names [(b) << /F (b.txt) /EF << /F 5 0 R >> >>] >> >>", ""), models.PDFA1b)
	want := `removed attached file "b.txt" (/EmbeddedFiles, 3 bytes): ISO 19005-1, 6.1.11 t2: `
	if !slices.ContainsFunc(got.report.Fixed, func(s string) bool { return strings.HasPrefix(s, want) }) {
		t.Errorf("Fixed = %q, want a line starting with %q", got.report.Fixed, want)
	}
	if strings.Contains(got.raw, "/EF") {
		t.Error("the output still embeds the file")
	}
}

// TestFixForbiddenFiles_BoundsTheSizesItReads pins that the files of one run
// share the byte budget their sizes are counted under, and that each goes
// whatever its size.
func TestFixForbiddenFiles_BoundsTheSizesItReads(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	data := attachedPDF("", "", "<< /Type /Filespec /F (b.txt) /EF << /F 7 0 R >> >>", textFile, "<< /Type /Filespec /F (c.txt) /EF << /F 5 0 R >> >>")
	_, alloc := newTestDoc(t, data)
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil, document.WithLimits(models.Limits{MaxEmbeddedFileBytes: 4}))
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}
	var vs []compliance.Violation
	for _, n := range []int{4, 6, 8} {
		vs = append(vs, compliance.Violation{Rule: compliance.Rule_19005_1_6_1_11_t01, Context: fmt.Sprintf("object %d: file specification contains EF key", n)})
	}
	fixes, err := fixForbiddenFiles(ctx, alloc, doc, Options{}, vs, "PDF/A-1b")
	if err != nil {
		t.Fatalf("fixForbiddenFiles: %v", err)
	}
	if len(fixes) != 3 {
		t.Fatalf("fixes = %q, want three", fixes)
	}
	for i, want := range []string{`"a.txt" (object 4, 3 bytes)`, `"b.txt" (object 6, more than 1 bytes)`, `"c.txt" (object 8, 3 bytes)`} {
		if !strings.Contains(fixes[i], want) {
			t.Errorf("fixes[%d] = %q, want it to hold %q", i, fixes[i], want)
		}
	}
}

// TestFixForbiddenFiles_DeclinesAnUnreadableContext pins that a context naming
// no object removes nothing rather than writing to a guessed one.
func TestFixForbiddenFiles_DeclinesAnUnreadableContext(t *testing.T) {
	t.Parallel()

	for _, s := range []string{
		"",
		"object 0: embedded file is not a PDF document",
		"object -4: embedded file is not a PDF document",
		"object x: embedded file is not a PDF document",
		"object 4 embedded file is not a PDF document",
		"page 4: something else entirely",
	} {
		doc, alloc := newTestDoc(t, attachedPDF("/AF [4 0 R]", ""))
		fixes, err := fixForbiddenFiles(context.Background(), alloc, doc, Options{},
			[]compliance.Violation{{Rule: compliance.Rule_19005_2_6_8_t05, Context: s}}, "PDF/A-2b")
		if err != nil {
			t.Fatalf("fixForbiddenFiles: %v", err)
		}
		if len(alloc.Pending()) != 0 || len(fixes) != 0 {
			t.Errorf("context %q: wrote %d objects, reported %q, want nothing", s, len(alloc.Pending()), fixes)
		}
	}
}

// TestMatchForbiddenFiles pins that the fixer claims the four rules forbidding
// an attached file and no neighbour sharing their clause: 6.1.11 is about
// permissions in ISO 19005-4, 6.9 about forms in ISO 19005-1 and optional
// content in ISO 19005-2.
func TestMatchForbiddenFiles(t *testing.T) {
	t.Parallel()

	for _, rule := range []compliance.Rule{
		compliance.Rule_19005_1_6_1_11_t01,
		compliance.Rule_19005_1_6_1_11_t02,
		compliance.Rule_19005_2_6_8_t05,
		compliance.Rule_19005_4_6_9_t03,
	} {
		if !matchForbiddenFiles(compliance.Violation{Rule: rule}) {
			t.Errorf("must match %s/%s t%d", rule.Specification, rule.Clause, rule.TestNumber)
		}
	}
	for _, rule := range []compliance.Rule{
		{Specification: "ISO_19005_4", Clause: "6.1.11", TestNumber: 1},
		{Specification: "ISO_19005_2", Clause: "6.9", TestNumber: 3},
		{Specification: "ISO_19005_3", Clause: "6.9", TestNumber: 3},
		{Specification: "ISO_19005_1", Clause: "6.9", TestNumber: 3},
		{Specification: "ISO_19005_4", Clause: "6.8", TestNumber: 5},
		{Specification: "ISO_19005_2", Clause: "6.8", TestNumber: 4},
		{Specification: "ISO_19005_3", Clause: "6.8", TestNumber: 5},
		{Specification: "ISO_19005_4", Clause: "6.9", TestNumber: 4},
	} {
		if matchForbiddenFiles(compliance.Violation{Rule: rule}) {
			t.Errorf("must not match %s/%s t%d", rule.Specification, rule.Clause, rule.TestNumber)
		}
	}
}

func TestParseFileSpecContext(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		in     string
		want   fileSpecAt
		wantOK bool
	}{
		{"object 6: embedded file is not a PDF document", fileSpecAt{object: 6}, true},
		{"object 6: file specification contains EF key", fileSpecAt{object: 6}, true},
		{"object 41: embedded file is not compliant with an accepted PDF/A part", fileSpecAt{object: 41}, true},
		{"object 5 /AF[0]: file specification contains EF key", fileSpecAt{5, "/AF[0]"}, true},
		{"object 3 /Annots[1]/A/R/C/D: embedded file is not a valid PDF", fileSpecAt{3, "/Annots[1]/A/R/C/D"}, true},
		{"object 7 /a: b: embedded file is not a PDF document", fileSpecAt{7, "/a: b"}, true},
		{"object 0: embedded file is not a PDF document", fileSpecAt{}, false},
		{"object -1: embedded file is not a PDF document", fileSpecAt{}, false},
		{"object : embedded file is not a PDF document", fileSpecAt{}, false},
		{"object 6 /Names/EmbeddedFiles", fileSpecAt{}, false},
		{"EmbeddedFiles key present in Names dictionary", fileSpecAt{}, false},
		{"", fileSpecAt{}, false},
	} {
		if got, ok := parseFileSpecContext(tc.in); got != tc.want || ok != tc.wantOK {
			t.Errorf("parseFileSpecContext(%q) = (%v, %v), want (%v, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}
