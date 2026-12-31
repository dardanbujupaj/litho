package pdf

import (
	"bytes"
	"context"
	"encoding/base64"
	"maps"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gotenberg/litho/internal/imagetest"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_ReportsAPictureDrawnInPart converts a JPEG whose data ends early
// in every converter that draws a picture, and through each of the ways a
// picture reaches a page beside the plain one: its report carries one warning,
// which a whole JPEG does not get.
func TestConvert_ReportsAPictureDrawnInPart(t *testing.T) {
	t.Parallel()
	whole := imagetest.JPEG(testPicture(200, 100), imagetest.JPEGOptions{Components: 3})
	for _, tc := range []struct {
		name string
		data []byte
		want int
	}{{"whole", whole, 0}, {"cut", whole[:len(whole)*3/4], 1}} {
		fonts := WithConvertFontDirs(convertFontDir(t))
		embedded := base64.StdEncoding.EncodeToString(tc.data)
		files := WithResources(fstest.MapFS{"a.jpg": {Data: tc.data}})
		web := func(src string, o ...HTMLOption) func() *Conversion {
			return func() *Conversion { return FromHTML(strings.NewReader(src), append(o, fonts, files)...) }
		}
		cases := reducedPictureConversions(t, tc.data, models.Limits{})
		maps.Copy(cases, map[string]func() *Conversion{
			"rtf": func() *Conversion { return FromRTF(bytes.NewReader(jpegPictureRTF(tc.data)), fonts) },
			"markdown": func() *Conversion {
				return FromMarkdown(strings.NewReader("![a](a.jpg)"), fonts, files)
			},
			"html, the picture twice": web(`<img src="a.jpg" alt=""><img src="a.jpg" alt="">`),
			"html, a background":      web(`<body style="background: url(a.jpg)">x`),
			"html, in an SVG drawing": web(`<svg width="40" height="20"><image href="a.jpg" width="40" height="20"/></svg>`),
			"html, an SVG file": web(`<img alt="" src="data:image/svg+xml;base64,` + base64.StdEncoding.EncodeToString([]byte(
				`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><image href="data:image/jpeg;base64,`+embedded+`" width="40" height="20"/></svg>`)) + `">`),
			"html, in the footer": web(`x`, WithFooter(models.PageBand{HTML: `<img src="a.jpg" alt="" style="width: 1cm">`})),
			"docx, past the pixel cap": func() *Conversion {
				return FromDOCX(bytes.NewReader(jpegPictureDOCX(t, tc.data)), fonts, WithConvertLimits(models.Limits{MaxImagePixels: 1000}))
			},
			"docx, a page background": func() *Conversion {
				tile := `<w:background w:color="F0E6C8"><v:background xmlns:v="urn:schemas-microsoft-com:vml"><v:fill r:id="rIda" type="tile"/></v:background></w:background><w:body>`
				return FromDOCX(bytes.NewReader(editParts(t, jpegPictureDOCX(t, tc.data), func(_, part string) string { return strings.Replace(part, `<w:body>`, tile, 1) })), fonts)
			},
			"eml, attached": func() *Conversion {
				return FromEML(strings.NewReader(emailHead+"Content-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: text/plain\n\nx\n"+
					"--b\nContent-Type: image/jpeg\nContent-Disposition: attachment; filename=a.jpg\nContent-Transfer-Encoding: base64\n\n"+embedded+"\n--b--\n"), fonts, WithEmailAttachments(models.EmailAttachmentsMerged))
			},
		})
		for name, conv := range cases {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				t.Parallel()
				rep, err := conv().WriteTo(context.Background(), &bytes.Buffer{})
				if err != nil {
					t.Fatal(err)
				}
				var got []models.ConvertWarning
				for _, w := range rep.Warnings {
					if strings.Contains(w.Message, "is drawn in part") {
						got = append(got, w)
					}
					if strings.Contains(w.Message, "left out") {
						t.Errorf("warning %+v", w)
					}
				}
				if len(got) != tc.want || tc.want == 1 && (got[0].Code != models.WarningPictureUnreadable || got[0].Effect != models.EffectOmitted) {
					t.Errorf("warnings %+v, want %d of a picture drawn in part", rep.Warnings, tc.want)
				}
				for _, w := range got {
					t.Log(w.Message)
				}
			})
		}
	}
}
