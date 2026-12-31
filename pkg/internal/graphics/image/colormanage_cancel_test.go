package image

import (
	"context"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/graphics/icc"
)

// TestColorTransform_CancelledReadIsNotKept pins that a profile read under a
// cancelled context leaves no trace in the document's cache: the next image,
// decoded under a live one, still reads its colours through the profile.
func TestColorTransform_CancelledReadIsNotKept(t *testing.T) {
	t.Parallel()

	outputIntent := "/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /DestOutputProfile 5 0 R >>]"
	for _, tc := range []struct {
		name, catalog string
		source        string
		cs            ast.PdfObject
		device        string
		n             int
		space         string
		samples       []byte
	}{
		{"an ICCBased space", "", "[/ICCBased 5 0 R]", ast.PdfArray{ast.PdfName("ICCBased"), ast.PdfIndirectRef{ObjectNum: 5}}, "DeviceRGB", 3, "RGB ", []byte{255, 0, 0}},
		{"DeviceCMYK under an output intent", outputIntent, "/DeviceCMYK", ast.PdfName("DeviceCMYK"), "DeviceCMYK", 4, "CMYK", []byte{255, 0, 0, 0}},
		{"DeviceRGB under an output intent", outputIntent, "/DeviceRGB", ast.PdfName("DeviceRGB"), "DeviceRGB", 3, "RGB ", []byte{255, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, doc, page := managedPDF(t, tc.catalog, tc.source, "", 1, tc.samples,
				profileObj(tc.n, flatProfile(tc.space, 25)))
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			colorTransform(cancelled, doc, tc.cs, tc.device, tc.n, icc.RelativeColorimetric, pageColorContext(ctx, doc, page))
			wantPixels(t, ctx, doc, page, grey25)
		})
	}
}

// TestColorTransform_NegativeReferenceLeavesTheDeviceSpaces pins that an
// ICCBased space naming an object no file can hold does not stand, in the
// document's cache, for the profile a device space is read through.
func TestColorTransform_NegativeReferenceLeavesTheDeviceSpaces(t *testing.T) {
	t.Parallel()

	ctx, doc, page := contextPDF(t, pdfContext{resources: "/ColorSpace << /CS0 [/ICCBased -1 0 R] >>"},
		"/DeviceCMYK", "", 1, []byte{255, 0, 0, 0})
	spaces, err := document.ResolveDict(ctx, doc, page.DrawResources["ColorSpace"])
	if err != nil {
		t.Fatalf("ResolveDict: %v", err)
	}
	colorTransform(ctx, doc, spaces["CS0"], "DeviceRGB", 3, icc.RelativeColorimetric, pageColorContext(ctx, doc, page))
	wantPixels(t, ctx, doc, page, cyan)
}
