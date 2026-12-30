package docx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
)

// TestRevisions_DeletedMath reads the revision mark a math run holds beside
// its text, and the one of an object's control character: the view that
// drops the text drops the run, and the object once it holds no run.
func TestRevisions_DeletedMath(t *testing.T) {
	t.Parallel()
	run := func(props, text string) string {
		return `<m:r>` + props + `<m:t>` + text + `</m:t></m:r>`
	}
	mark := func(kind string) string {
		return `<w:` + kind + ` w:id="1" w:author="Ada"><w:rPr><w:rFonts w:ascii="Cambria Math"/></w:rPr></w:` + kind + `>`
	}
	fraction := func(ctrl, num, den string) string {
		return `<m:f><m:fPr><m:ctrlPr>` + ctrl + `</m:ctrlPr></m:fPr><m:num>` + num + `</m:num><m:den>` + den + `</m:den></m:f>`
	}
	del, ins := mark("del"), mark("ins")
	for _, tc := range []struct {
		name, math string
		// want is the equation's description in each view, "" for none.
		want [3]string
	}{
		{"deleted run", run("", "a") + run(del, "b"), [3]string{"𝑎", "𝑎 𝑏", "𝑎 𝑏"}},
		{"inserted run", run("", "a") + run(ins, "b"), [3]string{"𝑎 𝑏", "𝑎", "𝑎 𝑏"}},
		{"deleted equation", run(del, "a"), [3]string{"", "𝑎", "𝑎"}},
		{"deleted fraction", run("", "a") + fraction(del, run(del, "b"), run(del, "c")), [3]string{"𝑎", "𝑎 𝑏 𝑐", "𝑎 𝑏 𝑐"}},
		{"fraction whose mark alone is deleted", fraction(del, run("", "b"), run("", "c")), [3]string{"𝑏 𝑐", "𝑏 𝑐", "𝑏 𝑐"}},
	} {
		for i, view := range views {
			b := buildWith(t, `<w:p><m:oMath>`+tc.math+`</m:oMath></w:p>`, nil, office.Options{TrackedChanges: view})
			got := ""
			for _, n := range role(b.root, "Formula") {
				got += n.Alt
			}
			if got != tc.want[i] {
				t.Errorf("%s, view %d: equation %q, want %q", tc.name, view, got, tc.want[i])
			}
		}
	}
}
