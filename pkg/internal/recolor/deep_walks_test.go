package recolor

import (
	"fmt"
	"runtime/debug"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/ast"
)

// TestDefaultAppearanceOfADeepField checks that the /DA of a field converts
// however many fields lie above it, and once when each names it twice: a
// viewer regenerating its appearance would paint the source color.
func TestDefaultAppearanceOfADeepField(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(64 << 20))
	for _, tt := range []struct {
		levels int
		kids   string
	}{{20_000, "%d 0 R"}, {300, "%[1]d 0 R %[1]d 0 R"}} {
		objs := make([]string, tt.levels)
		for i := range objs {
			objs[i] = "<< /T (a) /Kids [" + fmt.Sprintf(tt.kids, 6+i) + "] >>"
		}
		last := 5 + len(objs)
		objs = append(objs, "<< /T (z) /FT /Tx /DA (/Helv 0 Tf 1 0 0 rg) >>")
		r := recolorBytes(t, formPDF("<< /Fields [5 0 R] >>", "", objs...), cmyk, naive(Options{}))
		if got, want := daText(r.dict(ast.PdfIndirectRef{ObjectNum: last})["DA"]), "/Helv 0 Tf 0 1 1 0 k"; got != want {
			t.Errorf("%d fields deep: /DA %q, want %q", tt.levels, got, want)
		}
	}
}

// TestGreyGroupWhoseAlternateComesBack checks that a page group in a
// one-component ICCBased space whose profile does not read, and whose
// /Alternate leads back to it, keeps its space under a CMYK target: it reads as
// the device space of its /N, DeviceGray, as it does with no /Alternate.
func TestGreyGroupWhoseAlternateComesBack(t *testing.T) {
	t.Parallel()
	for _, alternate := range []string{"", "/Alternate [/ICCBased 5 0 R]", "/Alternate [/ICCBased 6 0 R]"} {
		r := recolorBytes(t, buildPDF([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 40 40] /Contents 4 0 R /Group << /S /Transparency /CS [/ICCBased 5 0 R] >> >>",
			stream("", "0 g 0 0 9 9 re f"),
			stream("/N 1 "+alternate, "not a profile"),
			stream("/N 1 /Alternate [/ICCBased 5 0 R]", "not a profile"),
		}), cmyk, naive(Options{}))
		group := r.dict(r.dict(ast.PdfIndirectRef{ObjectNum: 3})["Group"])
		if got := fmt.Sprint(group["CS"]); got != "[/ICCBased 5 0 R]" {
			t.Errorf("profile with %q: group /CS %s, want it kept", alternate, got)
		}
	}
}
