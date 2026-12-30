package pptx

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestPicture_UndrawnEffects checks that an effect of a picture that is not
// drawn says so, and that one that is drawn does not.
func TestPicture_UndrawnEffects(t *testing.T) {
	t.Parallel()
	for effect, want := range map[string]bool{`<a:alphaInv/>`: true, `<a:grayscl/>`: false} {
		_, warnings := readDeck(t, testDeck{
			slides: []testSlide{{
				tree: sp("P", `<a:prstGeom prst="rect"/><a:blipFill><a:blip r:embed="rIdP">`+effect+`</a:blip><a:stretch/></a:blipFill>`, ""),
				rels: `<Relationship Id="rIdP" Type="` + tRelImage + `" Target="../media/image1.png"/>`,
			}},
			parts: map[string]string{"ppt/media/image1.png": pngBytes(t)},
		})
		got := false
		for _, w := range warnings {
			got = got || w.Code == warn.ContentUnsupported
		}
		if got != want {
			t.Errorf("a picture under %s: warnings %+v, want one: %v", effect, warnings, want)
		}
	}
}
