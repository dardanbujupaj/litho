package page

import "testing"

// TestOverprintSpotInsideAnElement pins that a spot colour a soft mask's group or
// a pattern's cell paints shapes and fills under [Options.Overprint] as it does
// without: only the page group keeps spot colorant planes, folded into its
// process colorants once the page is drawn.
func TestOverprintSpotInsideAnElement(t *testing.T) {
	t.Parallel()
	const dark = "/ColorSpace << /Dark [/Separation /Dark /DeviceCMYK << /FunctionType 2 /Domain [0 1] /C0 [0 0 0 0] /C1 [0 0 0 1] /N 1 >>] >>"
	for name, f := range map[string]fixture{
		"soft mask": {
			page:    "/Resources << /ExtGState << /G << /SMask << /S /Luminosity /G 5 0 R >> >> >> >>",
			content: "1 0 0 rg 0 0 100 100 re f /G gs 0 0 1 rg 0 0 100 100 re f",
			objs:    []string{stream("/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency /CS /DeviceCMYK /I true >> /Resources << "+dark+" >>", "0 0 0 0 k 0 0 100 100 re f /Dark cs 1 scn 0 0 50 100 re f")},
		},
		"pattern": {
			page:    "/Resources << /Pattern << /P 5 0 R >> >>",
			content: "/Pattern cs /P scn 0 0 100 100 re f",
			objs:    []string{stream("/PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 100 100] /XStep 100 /YStep 100 /Resources << "+dark+" >>", "/Dark cs 1 scn 0 0 50 100 re f")},
		},
	} {
		want, got := drawWith(t, f, false), drawWith(t, f, true)
		for _, x := range []int{25, 75} {
			if a, b := at(t, want, x, 50), at(t, got, x, 50); !close8(a, b, 120) { // the CMYK page keeps red and blue apart by more
				t.Errorf("%s: at %d under overprint %v, without %v", name, x, b, a)
			}
		}
	}
}
