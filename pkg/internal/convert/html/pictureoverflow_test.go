package html

import (
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestPictureOverflow checks which elements an author's overflow: visible
// lets draw past their content box, and that no image does without it.
func TestPictureOverflow(t *testing.T) {
	t.Parallel()
	p := prep(t, `<style>.v { overflow: visible }</style>
		<img id=a src=i.png><img id=b class=v src=i.png>
		<video id=c poster=i.png></video><video id=d class=v poster=i.png></video>
		<input type=image id=e class=v src=i.png>
		<img id=f class=v style="overflow: hidden" src=i.png>
		<svg id=h width=9 height=9></svg><svg id=i class=v width=9 height=9></svg>
		<img id=g src=none.png alt="text">`,
		Options{Resources: fstest.MapFS{"i.png": {Data: pngBytes(t, 2, 1)}}})
	for id, want := range map[string]bool{"a": false, "b": true, "c": false, "d": true, "e": false, "f": false, "h": false, "i": true} {
		if n := byID(t, p.root, id); n.Kind != layout.Replaced || n.PictureOverflows != want {
			t.Errorf("#%s kind %v, overflows %v, want %v", id, n.Kind, n.PictureOverflows, want)
		}
	}
	if n := byID(t, p.root, "g"); n.Style.Overflow != css.OverflowVisible {
		t.Error("the alternative text of an image is clipped")
	}
}
