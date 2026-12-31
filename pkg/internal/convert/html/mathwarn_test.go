package html

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestMath_WarnsOfWhatItLeavesOut locks the warnings of a formula that is
// not drawn as its style asks, one for a document however often it happens.
func TestMath_WarnsOfWhatItLeavesOut(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]string{
		`<math><mi>x</mi><mi style="position:absolute">p</mi><mi style="position:fixed">q</mi></math>`: "an absolutely positioned part of a formula is not drawn",
		`<math style="font-size:2000pt"><mi>x</mi></math>`:                                             "a formula is set at a font size of 1440 points, the largest a formula takes",
		`<math><mi>x</mi><mi style="display:none">p</mi></math>`:                                       "",
	} {
		o, err := Options{}.withDefaults()
		if err != nil {
			t.Fatal(err)
		}
		p, err := prepare(t.Context(), []byte(src), o, testFonts(t))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, w := range p.warnings {
			if w.Code != warn.ContentUnsupported {
				continue
			}
			n++
			if w.Message != want {
				t.Errorf("%s: warning %q, want %q", src, w.Message, want)
			}
		}
		if (want != "") != (n == 1) {
			t.Errorf("%s: %d warnings", src, n)
		}
	}
}
