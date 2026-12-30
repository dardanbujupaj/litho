package remediation

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
)

func signedFormPDF() []byte {
	return signedFieldsPDF("4 0 R",
		"<< /FT /Sig /T (Sig1) /V 5 0 R /Rect [0 0 0 0] /Subtype /Widget /Type /Annot >>")
}

// signedFieldsPDF builds a one-page document whose form lists fields, with
// field as object 4, the signature as object 5 and others from object 6 up.
func signedFieldsPDF(fields, field string, others ...string) []byte {
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [" + fields + "] >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		field,
		"<< /Type /Sig /Filter /Adobe.PPKLite /ByteRange [0 100 200 50] /Contents <00> >>",
	}
	objs = append(objs, others...)
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.7\n")
	offs := make([]int, len(objs)+1)
	for i, o := range objs {
		offs[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f\r\n", len(objs)+1)
	for i := 1; i <= len(objs); i++ {
		fmt.Fprintf(&buf, "%010d 00000 n\r\n", offs[i])
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

// TestFixSignatureStrip pins the aggressive signature removal: the /V
// value disappears while the field survives, and preserve-content mode
// leaves the document untouched.
func TestFixSignatureStrip(t *testing.T) {
	ctx := context.Background()
	data := signedFormPDF()
	doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
	if err != nil {
		t.Fatalf("NewDocument: %v", err)
	}

	conservative := writer.NewObjAllocator(5)
	fixes, err := fixSignatureStrip(ctx, conservative, doc, Options{PreserveContent: true}, nil, "PDF/A-2b")
	if err != nil || fixes != nil || len(conservative.Pending()) != 0 {
		t.Fatalf("preserve-content mode must be a no-op, got fixes=%v pending=%d err=%v", fixes, len(conservative.Pending()), err)
	}

	alloc := writer.NewObjAllocator(5)
	fixes, err = fixSignatureStrip(ctx, alloc, doc, Options{PreserveContent: false}, nil, "PDF/A-2b")
	if err != nil {
		t.Fatalf("fixSignatureStrip: %v", err)
	}
	if len(fixes) != 1 {
		t.Fatalf("fixes = %v, want one description", fixes)
	}
	field, ok := alloc.Pending()[4].(ast.PdfDict)
	if !ok {
		t.Fatal("signature field not rewritten")
	}
	if _, hasV := field["V"]; hasV {
		t.Error("/V must be removed")
	}
	if ft, _ := field["FT"].(ast.PdfName); ft != "Sig" {
		t.Error("field itself must survive")
	}
}

// TestFixSignatureStrip_Inherited pins that a signature goes wherever its field
// takes its type or its value from the field above (ISO 32000-1, 12.7.3.1,
// Table 220), and that the value of a field of another type stays.
func TestFixSignatureStrip_Inherited(t *testing.T) {
	t.Parallel()
	const widget = "/Rect [0 0 0 0] /Subtype /Widget /Type /Annot"
	for _, tt := range []struct {
		name, field, parent string
		holder              int // the field that loses its /V, 0 for none
	}{
		{"type", "<< /T (a) /V 5 0 R /Parent 6 0 R " + widget + " >>", "<< /T (p) /FT /Sig /Kids [4 0 R] >>", 4},
		{"value", "<< /T (a) /FT /Sig /Parent 6 0 R " + widget + " >>", "<< /T (p) /V 5 0 R /Kids [4 0 R] >>", 6},
		{"both", "<< /T (a) /Parent 6 0 R " + widget + " >>", "<< /T (p) /FT /Sig /V 5 0 R /Kids [4 0 R] >>", 6},
		{"own type", "<< /T (a) /FT /Tx /V (text) /Parent 6 0 R " + widget + " >>", "<< /T (p) /FT /Sig /Kids [4 0 R] >>", 0},
		{"text value", "<< /T (a) /FT /Sig /Parent 6 0 R " + widget + " >>", "<< /T (p) /V (text) /Kids [4 0 R] >>", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			data := signedFieldsPDF("6 0 R", tt.field, tt.parent)
			doc, err := document.NewDocument(ctx, bytes.NewReader(data), int64(len(data)), nil)
			if err != nil {
				t.Fatal(err)
			}
			alloc := writer.NewObjAllocator(6)
			if _, err := fixSignatureStrip(ctx, alloc, doc, Options{}, nil, "PDF/A-2b"); err != nil {
				t.Fatal(err)
			}
			want := 0
			if tt.holder != 0 {
				want = 1
				field, _ := alloc.Pending()[tt.holder].(ast.PdfDict)
				if _, signed := field["V"]; field == nil || signed {
					t.Errorf("field %d is %v, want it without /V", tt.holder, field)
				}
			}
			if got := len(alloc.Pending()); got != want {
				t.Errorf("%d fields rewritten, want %d", got, want)
			}
		})
	}
}
