package odp

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestRead_ObjectWithoutPicture checks that an embedded or linked object without
// a picture of it says that it is left out, and that one with text in its place
// does not.
func TestRead_ObjectWithoutPicture(t *testing.T) {
	t.Parallel()
	frame := func(content string) string {
		return page(`<draw:frame svg:x="1cm" svg:y="1cm" svg:width="5cm" svg:height="2cm">` + content + `</draw:frame>`)
	}
	for name, tc := range map[string]struct {
		body, about string
		want        bool
	}{
		"linked object": {frame(`<draw:object xlink:href="http://example.invalid/a"/>`), "without a picture of it", true},
		"OLE object":    {frame(`<draw:object-ole xlink:href="./Object 1"/>`), "without a picture of it", true},
		"drawn object":  {frame(`<draw:object-ole xlink:href="./Object 1"/><draw:text-box><text:p>x</text:p></draw:text-box>`), "without a picture of it", false},
	} {
		_, warnings := read(t, flat{body: tc.body}.bytes())
		if got := hasWarningAbout(warnings, warn.ContentUnsupported, tc.about); got != tc.want {
			t.Errorf("%s: warnings %+v, want one about %q: %v", name, warnings, tc.about, tc.want)
		}
	}
}
