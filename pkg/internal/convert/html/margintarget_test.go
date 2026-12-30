package html

import (
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestMarginBox_WarnsOfAnUnresolvedTarget locks the warning of a page-margin
// box whose cross-reference names nothing, once for a document however many
// pages show the box.
func TestMarginBox_WarnsOfAnUnresolvedTarget(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ target, want string }{
		{"#gone", `"#gone", which no element of the document carries`},
		{"#none", `"#none", which no element of the document carries`},
		{"#end", ""},
	} {
		src := `<style>@page { size: 300pt 200pt; margin: 30pt; @bottom-center { content: "end p" target-counter("` + tt.target + `", page) } } p { break-after: page }</style><p>a</p><p>b</p><p id=end>c</p><p id=none style="display:none">d</p>`
		doc, err := Convert(t.Context(), strings.NewReader(src), testFonts(t), Options{})
		if err != nil {
			t.Fatal(err)
		}
		var got []typeset.Warning
		for _, w := range doc.Warnings {
			if w.Code == warn.LinkUnresolved {
				got = append(got, w)
			}
		}
		if tt.want == "" {
			if len(got) > 0 {
				t.Errorf("%s: warnings %v", tt.target, got)
			}
			continue
		}
		if len(got) != 1 || !strings.Contains(got[0].Message, tt.want) || got[0].Effect != warn.Omitted {
			t.Errorf("%s: warnings %v, want one naming %s", tt.target, got, tt.want)
		}
	}
}
