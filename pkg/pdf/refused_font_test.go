package pdf

import (
	"context"
	"fmt"
	"image"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// checkFontLimit checks that a page of one font fails to draw, and to give its
// text where text is set, with an error naming MaxStreamBytes under the default
// limits, the second time as the first, and does both under eight times the
// budget. font is the dictionary, object 5, and others the objects from 6 on.
func checkFontLimit(t *testing.T, content, font string, text bool, others ...string) {
	t.Helper()
	ctx := context.Background()
	data := limitsPDF(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Contents 4 0 R /Resources << /Font << /F 5 0 R >> >> >>",
		streamObj("", []byte(content)),
		font,
	}, others...)...)
	calls := map[string]func(r *Reader) error{
		"RenderPage": func(r *Reader) error {
			return r.RenderPage(ctx, 1, func(image.Image) error { return nil }, WithRenderDPI(36))
		},
	}
	if text {
		calls["ExtractText"] = func(r *Reader) error {
			_, err := r.ExtractText(ctx, 1)
			return err
		}
	}
	low := openLimited(t, data, models.Limits{})
	defer low.Close()
	raised := openLimited(t, data, models.Limits{MaxStreamBytes: 8 * limits.DefaultMaxStreamBytes})
	defer raised.Close()
	for what, call := range calls {
		checkNamesStreamBytes(t, what, call(low))
		checkNamesStreamBytes(t, what+" again", call(low))
		if err := call(raised); err != nil {
			t.Errorf("%s with the limit raised: %v", what, err)
		}
	}
}

// TestACMapPastItsBudgetFailsThePage pins that a page shows no text through a
// CMap litho did not read whole, the /Encoding and the /ToUnicode of its font
// alike.
func TestACMapPastItsBudgetFailsThePage(t *testing.T) {
	t.Parallel()
	program := func(body string) string {
		return streamObj("/Type /CMap /CMapName /C /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >>",
			[]byte("begincmap\n"+body+"endcmap\n"))
	}
	entries := func(n int, kind string, entry func(int) string) string {
		var b strings.Builder
		fmt.Fprintf(&b, "%d begin%s\n", n, kind)
		for i := range n {
			b.WriteString(entry(i) + "\n")
		}
		return b.String() + "end" + kind + "\n"
	}
	const space = "1 begincodespacerange <00000000> <FFFFFFFF> endcodespacerange\n"
	ranges := func(kind, dst string) string {
		return space + entries(5, kind, func(i int) string { return fmt.Sprintf("<%04X0000> <%04XFFFF> %s", i, i, dst) })
	}
	for name, c := range map[string]struct{ encoding, toUnicode string }{
		"code ranges": {encoding: ranges("cidrange", "1")},
		"codespace ranges": {encoding: entries(257, "codespacerange", func(i int) string { return fmt.Sprintf("<%04X0000> <%04XFFFF>", i, i) }) +
			"1 begincidrange <00000041> <00000042> 1 endcidrange\n"},
		"notdef entries": {encoding: space + entries(1025, "notdefrange", func(i int) string { return fmt.Sprintf("<%04X0000> <%04XFFFF> 1", i, i) }) +
			"1 begincidrange <00000041> <00000042> 1 endcidrange\n"},
		"Unicode ranges":     {toUnicode: ranges("bfrange", "<0041>")},
		"Unicode CID ranges": {toUnicode: ranges("cidrange", "65")},
		// What the CMap maps otherwise does not answer for it the second time.
		"Unicode CID ranges beside others": {toUnicode: ranges("cidrange", "65") + "1 beginbfchar <0041> <0041> endbfchar\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			content, encoding, toUnicode := "BT /F 20 Tf 10 10 Td <00000041> Tj ET", "7 0 R", ""
			if c.toUnicode != "" {
				content, encoding, toUnicode = "BT /F 20 Tf 10 10 Td <0041> Tj ET", "/Identity-H", "/ToUnicode 7 0 R"
			}
			checkFontLimit(t, content,
				"<< /Type /Font /Subtype /Type0 /BaseFont /Helvetica /Encoding "+encoding+" "+toUnicode+" /DescendantFonts [6 0 R] >>", true,
				"<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Helvetica /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor << /Type /FontDescriptor /FontName /Helvetica /Flags 32 >> >>",
				program(c.encoding+c.toUnicode))
		})
	}
}
