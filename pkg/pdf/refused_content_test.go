package pdf

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/models"
)

// refusedStreamBytes is the MaxStreamBytes the fixtures of this file read
// under: each holds one stream of more, and nothing else near it.
const refusedStreamBytes = 4 << 10

// contentPiece is a page a stream of its own is a piece of.
type contentPiece struct {
	// page is what the page dictionary holds besides its /MediaBox, and
	// content what the first stream of its /Contents draws.
	page, content string
	// dict and body are the piece, object 5.
	dict, body string
	// text is set when the piece shows text, which an extraction reads.
	text bool
	// other holds the objects from 6 on.
	other []string
}

// contentPieces are the streams a page is made of, each the piece of a page
// that paints it.
var contentPieces = map[string]contentPiece{
	"part of /Contents": {body: "BT /F0 20 Tf 10 10 Td (Piece) Tj ET", text: true},
	"form": {
		page: "/XObject << /X 5 0 R >>", content: "/X Do", text: true,
		dict: "/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F0 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >>",
		body: "BT /F0 20 Tf 10 10 Td (Piece) Tj ET",
	},
	"tiling pattern": {
		page: "/Pattern << /P 5 0 R >>", content: "/Pattern cs /P scn 0 0 100 100 re f",
		dict: "/PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >>",
		body: "0 0 5 5 re f",
	},
	"Type 3 glyph": {
		page:    "/Font << /T << /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /FirstChar 65 /LastChar 65 /Widths [1000] /Encoding << /Differences [65 /a] >> /CharProcs << /a 5 0 R >> >> >>",
		content: "BT /T 50 Tf 10 10 Td (A) Tj ET",
		body:    "1000 0 d0 0 0 1000 1000 re f",
	},
	"soft mask": {
		page: "/ExtGState << /G << /SMask << /S /Luminosity /G 5 0 R >> >> >>", content: "/G gs 0 0 100 100 re f",
		dict: "/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency /CS /DeviceGray >>",
		body: "1 g 0 0 50 100 re f",
	},
	"transfer function": {
		page: "/ExtGState << /G << /SMask << /S /Luminosity /G 6 0 R /TR 5 0 R >> >> >>", content: "/G gs 0 0 100 100 re f",
		dict: "/FunctionType 4 /Domain [0 1] /Range [0 1]", body: "{ 1 exch sub }",
		other: []string{streamObj("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency /CS /DeviceGray >>", []byte("1 g 0 0 50 100 re f"))},
	},
	"tint function": {
		page: "/ColorSpace << /S [/Separation /Spot /DeviceRGB 5 0 R] >>", content: "/S cs 1 scn 0 0 100 100 re f",
		dict: "/FunctionType 4 /Domain [0 1] /Range [0 1 0 1 0 1]", body: "{ dup dup }",
	},
	"font program": {
		page:    "/Font << /F << /Type /Font /Subtype /TrueType /BaseFont /Helvetica /FirstChar 65 /LastChar 65 /Widths [500] /FontDescriptor << /Type /FontDescriptor /FontName /Helvetica /Flags 32 /FontFile2 5 0 R >> >> >>",
		content: "BT /F 50 Tf 10 10 Td (A) Tj ET",
		body:    "no font",
	},
	"ToUnicode CMap": {
		page:    "/Font << /F << /Type /Font /Subtype /Type1 /BaseFont /Helvetica /ToUnicode 5 0 R >> >>",
		content: "BT /F 50 Tf 10 10 Td (A) Tj ET", text: true,
		body: "1 begincodespacerange <00> <FF> endcodespacerange 1 beginbfchar <41> <00500069006500630065> endbfchar",
	},
	"colour table": {
		page: "/ColorSpace << /I [/Indexed /DeviceRGB 1 5 0 R] >>", content: "/I cs 1 scn 0 0 100 100 re f",
		body: "abcdef",
	},
}

// pdf returns a page of the piece. The piece is padded with white space past
// refusedStreamBytes, or cut inside its Flate data for a damaged one.
func (p contentPiece) pdf(t *testing.T, damaged bool) []byte {
	t.Helper()
	data := deflated(t, []byte(p.body+strings.Repeat(" ", refusedStreamBytes)))
	if damaged {
		data = bytes.Repeat([]byte{0xff}, 40)
	}
	resources := p.page
	if resources == "" {
		resources = "/Font << /F0 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >>"
	}
	contents := "[4 0 R]"
	if p.content == "" {
		contents = "[4 0 R 5 0 R]"
	}
	return limitsPDF(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents " + contents + " /Resources << " + resources + " >> >>",
		streamObj("", []byte("0 0 1 1 re f\n"+p.content)),
		streamObj(p.dict+" /Filter /FlateDecode", data),
	}, p.other...)...)
}

// checkNamesStreamBytes reports a call that did not end with a [LimitError]
// naming MaxStreamBytes.
func checkNamesStreamBytes(t *testing.T, what string, err error) {
	t.Helper()
	checkNamesLimit(t, what, "MaxStreamBytes", err)
}

// checkNamesLimit reports a call that did not end with a [LimitError] naming
// field in its field and at the end of its message.
func checkNamesLimit(t *testing.T, what, field string, err error) {
	t.Helper()
	var limit *LimitError
	if !errors.As(err, &limit) || limit.Field != field || !strings.HasSuffix(err.Error(), "; raise Limits."+field) {
		t.Errorf("%s: %v, want an error naming %s", what, err, field)
	}
}

// TestStreamDiagnosticsNameTheLimit asserts that the stream diagnostics fail with
// a [LimitError] on an object past MaxStreamBytes, which may be a stream to list,
// and answer once the limit is raised.
func TestStreamDiagnosticsNameTheLimit(t *testing.T) {
	t.Parallel()
	data := limitsPDF("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [] /Count 0 >>",
		"["+strings.Repeat("<< /T (k) >>", 100_000)+"]")
	low, high := openLimited(t, data, models.Limits{MaxStreamBytes: 64 << 20}), openLimited(t, data, models.Limits{MaxStreamBytes: 512 << 20})
	for name, call := range map[string]func(*Reader) error{
		"UndecodableStreams": func(r *Reader) error { _, err := r.UndecodableStreams(t.Context()); return err },
		"SalvagedStreams":    func(r *Reader) error { _, err := r.SalvagedStreams(t.Context()); return err },
	} {
		checkNamesStreamBytes(t, name, call(low))
		if err := call(high); err != nil {
			t.Errorf("%s under a raised limit: %v", name, err)
		}
	}
}

// TestRefusedPiecesFailThePage pins that a page is never returned without a
// piece a limit refuses: drawing it, and extracting its text where the piece
// shows some, fail with a [LimitError]. The same page draws and reads once the
// limit is raised, and without the piece when the file damages it.
func TestRefusedPiecesFailThePage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	draw := func(r *Reader) error {
		return r.RenderPage(ctx, 1, func(image.Image) error { return nil }, WithRenderDPI(36))
	}
	low := models.Limits{MaxStreamBytes: refusedStreamBytes}
	for name, piece := range contentPieces {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := openLimited(t, piece.pdf(t, false), low)
			defer r.Close()
			checkNamesStreamBytes(t, "RenderPage", draw(r))
			checkNamesStreamBytes(t, "RenderPage again", draw(r)) // what the first kept answers no other way
			if piece.text {
				_, err := r.ExtractText(ctx, 1)
				checkNamesStreamBytes(t, "ExtractText", err)
				_, err = r.ExtractText(ctx, 1)
				checkNamesStreamBytes(t, "ExtractText again", err)
			}

			raised := openLimited(t, piece.pdf(t, false), models.Limits{MaxStreamBytes: 8 * refusedStreamBytes})
			defer raised.Close()
			if err := draw(raised); err != nil {
				t.Errorf("RenderPage with the limit raised: %v", err)
			}
			if text, err := raised.ExtractText(ctx, 1); err != nil || piece.text != strings.Contains(text, "Piece") {
				t.Errorf("ExtractText with the limit raised = %q, %v", text, err)
			}

			damaged := openLimited(t, piece.pdf(t, true), low)
			defer damaged.Close()
			if err := draw(damaged); err != nil {
				t.Errorf("RenderPage with the piece damaged: %v", err)
			}
			if _, err := damaged.ExtractText(ctx, 1); err != nil {
				t.Errorf("ExtractText with the piece damaged: %v", err)
			}
		})
	}
}

// TestRenderRefusesPageContentPastItsBudget pins that a page whose streams pass
// the page budget together is not drawn blank.
func TestRenderRefusesPageContentPastItsBudget(t *testing.T) {
	t.Parallel()
	r := openLimited(t, heavyPagePDF(), models.Limits{MaxStreamBytes: 64 << 10})
	defer r.Close()
	err := r.RenderPage(context.Background(), 1, func(image.Image) error { return nil }, WithRenderDPI(36))
	checkNamesStreamBytes(t, "RenderPage", err)
}

// TestStampPDF_RefusesASourcePastTheLimit pins that a stamp of a page one of
// whose content streams passes MaxStreamBytes fails, rather than stamp the page
// without it, where one the file damages is left out as a viewer leaves it out.
func TestStampPDF_RefusesASourcePastTheLimit(t *testing.T) {
	t.Parallel()
	piece := contentPieces["part of /Contents"]
	stamp := func(damaged bool) error {
		target := openLimited(t, minimalPDF(), models.Limits{})
		defer target.Close()
		source := openLimited(t, piece.pdf(t, damaged), models.Limits{MaxStreamBytes: refusedStreamBytes})
		defer source.Close()
		w := NewWriter(target)
		defer w.Close()
		if err := w.StampPDF(PDFStamp{Source: source}); err != nil {
			t.Fatal(err)
		}
		return w.WriteTo(context.Background(), io.Discard)
	}
	checkNamesStreamBytes(t, "WriteTo", stamp(false))
	if err := stamp(true); err != nil {
		t.Errorf("WriteTo with the stream damaged: %v", err)
	}
}

// TestCopiesRefuseAnObjectPastTheLimit pins that no call that copies a document
// writes null in place of an object past the limit on what its parse holds: a
// page's private data of 60,000 dictionaries, past the 16 MiB bound of a 64 MiB
// stream budget.
func TestCopiesRefuseAnObjectPastTheLimit(t *testing.T) {
	if raceEnabled {
		t.Skip("runs in one goroutine, where the race detector has nothing to report")
	}
	t.Parallel()
	ctx := context.Background()
	data := limitsPDF(
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /PieceInfo << /App << /Private 5 0 R >> >> >>",
		streamObj("", []byte("0 0 1 1 re f")),
		"["+strings.Repeat("<</A 1>>", 60_000)+"]",
	)
	calls := map[string]func(r *Reader) error{
		"Merge": func(r *Reader) error { return Merge(ctx, []*Reader{r}, io.Discard) },
		"Split": func(r *Reader) error { return Split(ctx, r, []int{1}, io.Discard) },
		"WriteTo": func(r *Reader) error {
			w := NewWriter(r)
			defer w.Close()
			return w.WriteTo(ctx, io.Discard, WithFullRewrite())
		},
		"Compose": func(r *Reader) error {
			return Compose(ctx, 100, 100, []Placement{{Source: r, Page: 1, Scale: 1}}, io.Discard)
		},
	}
	for name, call := range calls {
		r := openLimited(t, data, models.Limits{MaxStreamBytes: 64 << 20})
		err := call(r)
		if name == "Compose" {
			// The page is drawn as a form, which takes none of its private data.
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		} else {
			checkNamesStreamBytes(t, name, err)
		}
		_ = r.Close()
		r = openLimited(t, data, models.Limits{})
		if err := call(r); err != nil {
			t.Errorf("%s under the default limits: %v", name, err)
		}
		_ = r.Close()
	}
}

// TestValidationReportsARefusedPieceAsNotChecked pins that validation names the
// limit a content stream passes among the parts it did not check, and names
// nothing for a damaged one.
func TestValidationReportsARefusedPieceAsNotChecked(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"part of /Contents", "form"} {
		for _, damaged := range []bool{false, true} {
			r := openLimited(t, contentPieces[name].pdf(t, damaged), models.Limits{MaxStreamBytes: refusedStreamBytes})
			var unchecked []models.Unchecked
			if _, err := r.ValidatePDFA(context.Background(), models.PDFA2b, WithUncheckedReport(&unchecked)); err != nil {
				t.Fatalf("%s: ValidatePDFA: %v", name, err)
			}
			named := false
			for _, u := range unchecked {
				named = named || u.What == "content stream past a bound of MaxStreamBytes (4096 bytes) not checked"
			}
			if named == damaged {
				t.Errorf("%s, damaged %v: not checked: %+v", name, damaged, unchecked)
			}
			_ = r.Close()
		}
	}
}

// TestListImagesFailsOnADoneContext pins that a listing a done context cuts
// short is no list.
func TestListImagesFailsOnADoneContext(t *testing.T) {
	t.Parallel()
	r := openLimited(t, contentPieces["form"].pdf(t, false), models.Limits{})
	defer r.Close()
	if _, err := r.ExtractImages(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := r.ExtractImages(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("ExtractImages = %v, %v; want context.Canceled", got, err)
	}
}

// TestRemediationKeepsARefusedPiece pins that a repair writes back no page
// content short of a stream past MaxStreamBytes: the output, read under the
// default limits, still shows the text of that stream.
func TestRemediationKeepsARefusedPiece(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, repair := range map[string]func(w *Writer) error{
		"RemediatePDFA": func(w *Writer) error {
			_, err := w.RemediatePDFA(ctx, models.PDFA2a)
			return err
		},
		"RemediatePDFUA": func(w *Writer) error {
			_, err := w.RemediatePDFUA(ctx, models.PDFUA1)
			return err
		},
	} {
		data := contentPieces["part of /Contents"].pdf(t, false)
		w := NewWriter(openLimited(t, data, models.Limits{MaxStreamBytes: refusedStreamBytes}))
		if err := repair(w); err != nil {
			t.Logf("%s: %v", name, err)
		}
		var out bytes.Buffer
		if err := w.WriteTo(ctx, &out); err != nil {
			t.Fatalf("%s: WriteTo: %v", name, err)
		}
		_ = w.Close()
		r := openLimited(t, out.Bytes(), models.Limits{})
		if text, err := r.ExtractText(ctx, 1, WithArtifacts()); err != nil || !strings.Contains(text, "Piece") {
			t.Errorf("%s: ExtractText of the output = %q, %v; want the text of the refused stream", name, text, err)
		}
		_ = r.Close()
	}
}

// TestFlattenTransparencyRefusesAPieceItCannotRead pins that transparency
// inside a form past MaxStreamBytes is not reported as none.
func TestFlattenTransparencyRefusesAPieceItCannotRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	piece := contentPiece{
		page: "/XObject << /X 5 0 R >>", content: "/X Do",
		dict: "/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /ExtGState << /G << /ca 0.5 >> >> >>",
		body: "/G gs 0 0 100 100 re f",
	}
	flatten := func(limit int64) error {
		w := NewWriter(openLimited(t, piece.pdf(t, false), models.Limits{MaxStreamBytes: limit}))
		defer w.Close()
		_, err := w.FlattenTransparency(ctx, WithFlattenDPI(72))
		return err
	}
	checkNamesStreamBytes(t, "FlattenTransparency", flatten(refusedStreamBytes))
	if err := flatten(1 << 20); err != nil {
		t.Errorf("FlattenTransparency with the limit raised: %v", err)
	}
}

// refusedObject is an entry whose value, 60,000 dictionaries, has the object
// that holds it take more than the 16 MiB bound of a 64 MiB stream budget.
var refusedObject = "/Private [" + strings.Repeat("<</A 1>>", 60_000) + "]"

// checkRefusedObject runs call on data, whose object holding [refusedObject] is
// past the limit, then with the limit raised.
func checkRefusedObject(t *testing.T, name string, data []byte, call func(r *Reader) error) {
	t.Helper()
	r := openLimited(t, data, models.Limits{MaxStreamBytes: 64 << 20})
	checkNamesStreamBytes(t, name, call(r))
	_ = r.Close()
	r = openLimited(t, data, models.Limits{})
	if err := call(r); err != nil {
		t.Errorf("%s under the default limits: %v", name, err)
	}
	_ = r.Close()
}

// TestPagePastTheObjectLimitIsLeftOutOfNothing pins that a page whose own
// dictionary passes the object limit, or a dictionary the page tree walk reads
// of it, fails every call that needs the pages, and that validation says it did
// not check it: the pages after it would otherwise take its number, and a copy
// would lose it.
func TestPagePastTheObjectLimitIsLeftOutOfNothing(t *testing.T) {
	if raceEnabled {
		t.Skip("runs in one goroutine, where the race detector has nothing to report")
	}
	t.Parallel()
	ctx := context.Background()
	doc := func(page, resources string) []byte {
		return limitsPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources 5 0 R "+page+" >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
			"<< /ExtGState << >> "+resources+" >>",
		)
	}
	write := func(r *Reader, prepare func(w *Writer) error, opts ...WriteOption) error {
		w := NewWriter(r)
		defer w.Close()
		if err := prepare(w); err != nil {
			return err
		}
		return w.WriteTo(ctx, io.Discard, opts...)
	}
	calls := map[string]func(r *Reader) error{
		"PageCount": func(r *Reader) error {
			n, err := r.PageCount(ctx)
			if err == nil && n != 2 {
				t.Errorf("PageCount = %d, want 2", n)
			}
			return err
		},
		"UnreadablePages": func(r *Reader) error { _, err := r.UnreadablePages(ctx); return err },
		"HasFormFields":   func(r *Reader) error { _, err := r.HasFormFields(ctx); return err },
		"FormFields":      func(r *Reader) error { _, err := r.FormFields(ctx); return err },
		"Merge":           func(r *Reader) error { return Merge(ctx, []*Reader{r}, io.Discard) },
		"Split":           func(r *Reader) error { return Split(ctx, r, []int{1}, io.Discard) },
		"WriteTo, full rewrite": func(r *Reader) error {
			return write(r, func(*Writer) error { return nil }, WithFullRewrite())
		},
		"WriteTo, a page rotated": func(r *Reader) error {
			return write(r, func(w *Writer) error { return w.RotatePages(90, 1) })
		},
		"RemediatePDFA": func(r *Reader) error {
			return write(r, func(w *Writer) error { _, err := w.RemediatePDFA(ctx, models.PDFA2b); return err })
		},
	}
	for name, call := range calls {
		checkRefusedObject(t, name, doc(refusedObject, ""), call)
	}
	checkRefusedObject(t, "PageCount, the resources", doc("", refusedObject), calls["PageCount"])

	r := openLimited(t, doc(refusedObject, ""), models.Limits{MaxStreamBytes: 64 << 20})
	defer r.Close()
	var unchecked []models.Unchecked
	if _, err := r.ValidatePDFA(ctx, models.PDFA2b, WithUncheckedReport(&unchecked)); err != nil {
		t.Fatalf("ValidatePDFA: %v", err)
	}
	if want := "page tree node past a bound of MaxStreamBytes (67108864 bytes) not checked"; !slices.ContainsFunc(unchecked, func(u models.Unchecked) bool { return u.What == want }) {
		t.Errorf("not checked: %+v, want %q", unchecked, want)
	}
}

// TestListingsRefuseWhatPassesTheObjectLimit pins that a form field, a signed
// field, an outline item or an annotation past the object limit fails the call
// that lists its kind, and a copy that carries the outline, rather than come
// back as a list, or a copy, without it.
func TestListingsRefuseWhatPassesTheObjectLimit(t *testing.T) {
	if raceEnabled {
		t.Skip("runs in one goroutine, where the race detector has nothing to report")
	}
	t.Parallel()
	ctx := context.Background()
	data := limitsPDF(
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> /Outlines << /Type /Outlines /First 5 0 R /Last 6 0 R /Count 2 >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Annots [7 0 R] >>",
		"<< /FT /Sig /T (Signed) /V << /Type /Sig /Filter /Adobe.PPKLite /ByteRange [0 1 2 1] /Contents <00> >> "+refusedObject+" >>",
		"<< /Title (First) /Parent 1 0 R /Next 6 0 R >>",
		"<< /Title (Second) /Parent 1 0 R /Prev 5 0 R "+refusedObject+" >>",
		"<< /Type /Annot /Subtype /Square /Rect [0 0 10 10] "+refusedObject+" >>",
	)
	listed := func(n, want int, err error) error {
		if err == nil && n != want {
			t.Errorf("listed %d, want %d", n, want)
		}
		return err
	}
	for name, call := range map[string]func(r *Reader) error{
		"FormFields":         func(r *Reader) error { l, err := r.FormFields(ctx); return listed(len(l), 1, err) },
		"FormData":           func(r *Reader) error { _, err := r.FormData(ctx); return err },
		"ExtractSignatures":  func(r *Reader) error { l, err := r.ExtractSignatures(ctx); return listed(len(l), 1, err) },
		"HasSignatures":      func(r *Reader) error { _, err := r.HasSignatures(ctx); return err },
		"Bookmarks":          func(r *Reader) error { l, err := r.Bookmarks(ctx); return listed(len(l), 2, err) },
		"ExtractAnnotations": func(r *Reader) error { l, err := r.ExtractAnnotations(ctx, 1); return listed(len(l), 1, err) },
	} {
		checkRefusedObject(t, name, data, call)
	}

	outline := limitsPDF(
		"<< /Type /Catalog /Pages 2 0 R /Outlines << /Type /Outlines /First 4 0 R /Last 5 0 R /Count 2 >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] >>",
		"<< /Title (First) /Parent 1 0 R /Next 5 0 R >>",
		"<< /Title (Second) /Parent 1 0 R /Prev 4 0 R "+refusedObject+" >>",
	)
	checkRefusedObject(t, "Merge", outline, func(r *Reader) error {
		return Merge(ctx, []*Reader{r}, io.Discard)
	})
	checkRefusedObject(t, "Split", outline, func(r *Reader) error {
		return Split(ctx, r, []int{1}, io.Discard)
	})
}

// TestGeneratedBookmarksRefuseAPageTheyCannotRead pins that the headings of a
// page whose content passes MaxStreamBytes are not left out of the outline made
// of them.
func TestGeneratedBookmarksRefuseAPageTheyCannotRead(t *testing.T) {
	t.Parallel()
	for _, damaged := range []bool{false, true} {
		r := openLimited(t, contentPieces["part of /Contents"].pdf(t, damaged), models.Limits{MaxStreamBytes: refusedStreamBytes})
		_, err := r.GenerateBookmarks(context.Background(), BookmarkGenerationOptions{})
		if !damaged {
			checkNamesStreamBytes(t, "GenerateBookmarks", err)
		} else if err != nil {
			t.Errorf("GenerateBookmarks with the stream damaged: %v", err)
		}
		_ = r.Close()
	}
}

// TestContentBehindAnImageFilterIsDamage pins that a part of a page's content,
// or a form, that an image codec encodes holds no operators: every reading
// leaves it out as damage, whatever its size, and none fails naming a limit
// its samples would pass.
func TestContentBehindAnImageFilterIsDamage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const side = 64
	jpeg := imagetest.JPEG(image.NewRGBA(image.Rect(0, 0, side, side)), imagetest.JPEGOptions{Components: 3})
	doc := func(dict string, data []byte) []byte {
		return limitsPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents [4 0 R 5 0 R] /Resources << /Font << /F0 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> /XObject << /X 5 0 R >> >> >>",
			streamObj("", []byte("BT /F0 20 Tf 10 10 Td (Body) Tj ET /X Do")),
			streamObj("/Type /XObject /Subtype /Form /BBox [0 0 100 100] "+dict, data),
		)
	}
	for name, data := range map[string][]byte{
		"DCTDecode":             doc("/Filter /DCTDecode", jpeg),
		"DCT":                   doc("/Filter /DCT", jpeg),
		"DCTDecode in an array": doc("/Filter [/FlateDecode /DCTDecode]", deflated(t, jpeg)),
		"CCITTFaxDecode":        doc("/Filter /CCITTFaxDecode /DecodeParms << /K -1 /Columns 100000 /Rows 100000 >>", []byte{0, 0x10, 0x01}),
	} {
		for _, pixels := range []int64{0, side * side / 4} {
			r := openLimited(t, data, models.Limits{MaxImagePixels: pixels})
			text, err := r.ExtractText(ctx, 1)
			if err != nil || strings.TrimSpace(text) != "Body" {
				t.Errorf("%s, %d pixels: ExtractText = %q, %v; want Body", name, pixels, text, err)
			}
			skipped, err := r.SkippedPageContent(ctx)
			if err != nil || len(skipped) != 1 || skipped[0].ObjectNum != 5 {
				t.Errorf("%s, %d pixels: SkippedPageContent = %+v, %v; want object 5", name, pixels, skipped, err)
			}
			if _, err := drawPage(ctx, r, 1); err != nil {
				t.Errorf("%s, %d pixels: RenderPage: %v", name, pixels, err)
			}
			w := NewWriter(r)
			w.AutoTag()
			if err := w.StampPDF(PDFStamp{Source: r}); err != nil {
				t.Fatal(err)
			}
			if err := w.WriteTo(ctx, io.Discard); err != nil {
				t.Errorf("%s, %d pixels: WriteTo: %v", name, pixels, err)
			}
			_ = w.Close()
			_ = r.Close()
		}
	}
}

// TestAutoTagKeepsARefusedFormOutOfTheArtifacts pins that a form past
// MaxStreamBytes, which may show text, is not tagged as decoration: its text,
// read under the default limits, is still text of the page.
func TestAutoTagKeepsARefusedFormOutOfTheArtifacts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	piece := contentPieces["form"]
	piece.page += " /Font << /F0 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >>"
	piece.content = "BT /F0 20 Tf 10 50 Td (Body) Tj ET /X Do"
	w := NewWriter(openLimited(t, piece.pdf(t, false), models.Limits{MaxStreamBytes: refusedStreamBytes}))
	defer w.Close()
	report := w.AutoTag()
	var out bytes.Buffer
	if err := w.WriteTo(ctx, &out); err != nil || !report.Applied || report.Skipped != nil {
		t.Fatalf("AutoTag: %v, %+v", err, report)
	}
	r := openLimited(t, out.Bytes(), models.Limits{})
	defer r.Close()
	if text, err := r.ExtractText(ctx, 1); err != nil || !strings.Contains(text, "Body") || !strings.Contains(text, "Piece") {
		t.Errorf("ExtractText of the output = %q, %v; want the text of the page and of its form", text, err)
	}
}

// TestAProfilePastItsLimitFailsThePage pins that no page is drawn, and no image
// decoded, in the device space of a colour profile a limit refuses, whether the
// profile is that of a colour, of an image, or of the output intent the device
// colours are read through. A profile the file damages falls back as before.
func TestAProfilePastItsLimitFailsThePage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const capped = 16<<20 + 1 // a byte past the bound of a profile under the default limits
	for name, c := range map[string]struct {
		catalog, resources, content string
		size                        int
		low, raised                 int64
		image                       bool
	}{
		"colour": {
			resources: "/ColorSpace << /C [/ICCBased 5 0 R] >>", content: "/C cs 1 0 0 scn 0 0 100 100 re f",
			size: 2 * refusedStreamBytes, low: refusedStreamBytes, raised: 8 * refusedStreamBytes,
		},
		"image":         {content: "100 0 0 100 0 0 cm /Im Do", size: 2 * refusedStreamBytes, low: refusedStreamBytes, raised: 8 * refusedStreamBytes, image: true},
		"image, capped": {content: "100 0 0 100 0 0 cm /Im Do", size: capped, raised: 512 << 20, image: true},
		"output intent": {
			catalog: "/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFX /DestOutputProfile 5 0 R >>]", content: "1 0 0 0 k 0 0 100 100 re f",
			size: 2 * refusedStreamBytes, low: refusedStreamBytes, raised: 8 * refusedStreamBytes,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pdf := func(profile []byte) []byte {
				return limitsPDF(
					"<< /Type /Catalog /Pages 2 0 R "+c.catalog+" >>",
					"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
					"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /XObject << /Im 6 0 R >> "+c.resources+" >> >>",
					streamObj("", []byte(c.content)),
					streamObj("/N 3 /Filter /FlateDecode", profile),
					streamObj("/Type /XObject /Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace [/ICCBased 5 0 R]", []byte("abc")),
				)
			}
			calls := map[string]func(r *Reader) error{
				"RenderPage": func(r *Reader) error {
					return r.RenderPage(ctx, 1, func(image.Image) error { return nil }, WithRenderDPI(36))
				},
				"ConvertColors": func(r *Reader) error {
					w := NewWriter(r)
					defer w.Close()
					_, err := w.ConvertColors(ctx, CMYKColorTarget(), WithReplacedOutputIntents())
					return err
				},
			}
			if c.image {
				calls["DecodeImage"] = func(r *Reader) error {
					_, err := r.DecodeImage(ctx, 1, "Im")
					return err
				}
			}
			sound := pdf(deflated(t, make([]byte, c.size)))
			low := openLimited(t, sound, models.Limits{MaxStreamBytes: c.low})
			defer low.Close()
			raised := openLimited(t, sound, models.Limits{MaxStreamBytes: c.raised})
			defer raised.Close()
			damaged := openLimited(t, pdf(bytes.Repeat([]byte{0xff}, 40)), models.Limits{MaxStreamBytes: c.low})
			defer damaged.Close()
			for what, call := range calls {
				checkNamesStreamBytes(t, what, call(low))
				checkNamesStreamBytes(t, what+" again", call(low))
				if err := call(raised); err != nil {
					t.Errorf("%s with the limit raised: %v", what, err)
				}
				if err := call(damaged); err != nil {
					t.Errorf("%s with the profile damaged: %v", what, err)
				}
			}
		})
	}
}

// TestAJPEG2000ImagePastItsLimitFailsThePage pins that an image whose colour
// space is that of its JPEG 2000 data, of more samples than MaxImagePixels
// admits, fails the page and the decoding with an error naming it.
func TestAJPEG2000ImagePastItsLimitFailsThePage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	data, err := os.ReadFile("../internal/filter/testdata/rgba.jp2") // 9 x 7 pixels of four channels
	if err != nil {
		t.Fatal(err)
	}
	for _, pixels := range []int64{60, 63} {
		r := openLimited(t, limitsPDF(
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /XObject << /Im 5 0 R >> >> >>",
			streamObj("", []byte("100 0 0 100 0 0 cm /Im Do")),
			streamObj("/Type /XObject /Subtype /Image /Width 6 /Height 10 /Filter /JPXDecode", data),
		), models.Limits{MaxImagePixels: pixels})
		defer r.Close()
		drawErr := r.RenderPage(ctx, 1, func(image.Image) error { return nil }, WithRenderDPI(36))
		_, decodeErr := r.DecodeImage(ctx, 1, "Im")
		if pixels < 63 {
			checkNamesLimit(t, "RenderPage", "MaxImagePixels", drawErr)
			checkNamesLimit(t, "DecodeImage", "MaxImagePixels", decodeErr)
		} else if drawErr != nil || decodeErr != nil {
			t.Errorf("with the limit raised: RenderPage %v, DecodeImage %v", drawErr, decodeErr)
		}
	}
}
