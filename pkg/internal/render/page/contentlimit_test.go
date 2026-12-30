package page

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestContentPastStreamBytes draws a page whose form, pattern, glyph, soft mask,
// function or image passes MaxStreamBytes: the render ends, naming the limit, in
// place of a page without it, and draws once the limit is raised.
func TestContentPastStreamBytes(t *testing.T) {
	t.Parallel()
	const limit = 20_000
	long := func(paint string) []byte { return append(bytes.Repeat([]byte{' '}, limit), paint...) }
	function := deflated(fmt.Sprintf("/FunctionType 0 /Domain [0 1] /Range [0 1] /Size [%d] /BitsPerSample 8", limit+1), make([]byte, limit+1))
	group := "/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Group << /S /Transparency /CS /DeviceGray >>"
	grey := func(entries string, side int) string {
		return deflated(fmt.Sprintf("/Subtype /Image /Width %d /Height %d /BitsPerComponent 8 /ColorSpace /DeviceGray %s", side, side, entries), make([]byte, side*side))
	}
	for name, f := range map[string]fixture{
		"page":    {content: string(long("0 0 9 9 re f"))},
		"form":    {page: "/Resources << /XObject << /X 5 0 R >> >>", content: "/X Do", objs: []string{deflated("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", long("0 0 9 9 re f"))}},
		"group":   {page: "/Resources << /XObject << /X 5 0 R >> >>", content: "/X Do", objs: []string{deflated(group, long("0 0 9 9 re f"))}},
		"pattern": {page: "/Resources << /Pattern << /P 5 0 R >> >>", content: "/Pattern cs /P scn 0 0 100 100 re f", objs: []string{deflated("/PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 9 9] /XStep 9 /YStep 9 /Resources << >>", long("0 0 4 4 re f"))}},
		"Type 3 glyph": {page: "/Resources << /Font << /F << /Type /Font /Subtype /Type3 /FontBBox [0 0 1 1] /FontMatrix [1 0 0 1 0 0] /FirstChar 97 /LastChar 97 /Widths [1] /Encoding << /Differences [97 /a] >> /CharProcs << /a 5 0 R >> >> >> >>",
			content: "BT /F 50 Tf (a) Tj ET", objs: []string{deflated("", long("1 0 d0 0 0 1 1 re f"))}},
		"soft mask":              {page: "/Resources << /ExtGState << /G << /SMask << /S /Luminosity /G 5 0 R >> >> >> >>", content: "/G gs 0 0 100 100 re f", objs: []string{deflated(group, long("1 g 0 0 9 9 re f"))}},
		"soft mask function":     {page: "/Resources << /ExtGState << /G << /SMask << /S /Luminosity /G 5 0 R /TR 6 0 R >> >> >> >>", content: "/G gs 0 0 100 100 re f", objs: []string{stream(group, "1 g 0 0 9 9 re f"), function}},
		"transfer function":      {page: "/Resources << /ExtGState << /G << /TR 5 0 R >> >> >>", content: "/G gs 0 0 100 100 re f", objs: []string{function}},
		"tint transform":         {page: "/Resources << /ColorSpace << /S [/Separation /Spot /DeviceGray 5 0 R] >> >>", content: "/S cs 1 scn 0 0 100 100 re f", objs: []string{function}},
		"profile":                {page: "/Resources << /ColorSpace << /S [/ICCBased 5 0 R] >> >>", content: "/S cs 1 scn 0 0 100 100 re f", objs: []string{deflated("/N 1", append(liftedGreyProfile(), make([]byte, limit)...))}},
		"image":                  {page: "/Resources << /XObject << /X 5 0 R >> >>", content: "/X Do", objs: []string{grey("", 150)}},
		"image mask":             {page: "/Resources << /XObject << /X 5 0 R >> >>", content: "/X Do", objs: []string{deflated("/Subtype /Image /ImageMask true /Width 2000 /Height 100", make([]byte, 25_000))}},
		"soft mask of an image":  {page: "/Resources << /XObject << /X 5 0 R >> >>", content: "/X Do", objs: []string{grey("/SMask 6 0 R", 1), grey("", 150)}},
		"matted mask":            {page: "/Resources << /XObject << /X 5 0 R >> >>", content: "/X Do", objs: []string{grey("/SMask 6 0 R", 1), grey("/Matte [0]", 150)}},
		"annotation":             {page: "/Annots [<< /Type /Annot /Subtype /Stamp /Rect [0 0 50 50] /F 4 /AP << /N 5 0 R >> >>]", objs: []string{deflated("/Type /XObject /Subtype /Form /BBox [0 0 100 100]", long("0 0 9 9 re f"))}},
		"image of a blend group": {page: "/Group << /S /Transparency /CS /DeviceCMYK >> /Resources << /XObject << /X 5 0 R >> /ExtGState << /G << /ca 0.5 >> >> >>", content: "/G gs /X Do", objs: []string{grey("", 150)}},
	} {
		for _, tc := range []struct {
			limit int64
			fails bool
		}{{limit, true}, {8 * limit, false}} {
			doc, pg := open(t, f.bytes(), models.Limits{MaxStreamBytes: tc.limit})
			_, report, err := Render(t.Context(), doc, pg, f.options())
			switch {
			case !tc.fails && (err != nil || report.Unsupported[Skipped] != 0):
				t.Errorf("%s within %d bytes: %v, %v", name, tc.limit, err, report.Unsupported)
			case tc.fails && (!errors.Is(err, ErrTooLarge) || limits.Field(err) != "MaxStreamBytes"):
				t.Errorf("%s within %d bytes: %v, want ErrTooLarge naming MaxStreamBytes", name, tc.limit, err)
			}
		}
	}
}
