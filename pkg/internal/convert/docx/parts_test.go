package docx

import (
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/internal/warn"
)

// TestConvert_ReportsMissingParts converts a document whose picture names no
// relationship, or whose relationships part does not parse: each is reported
// as a workbook's is, and a page background without a picture is not.
func TestConvert_ReportsMissingParts(t *testing.T) {
	t.Parallel()
	pic := `<w:p><w:r><w:drawing><wp:inline><wp:extent cx="1270000" cy="635000"/><wp:docPr id="1" name="p"/>` + graphic("") + `</wp:inline></w:drawing></w:r></w:p>`
	tiled := `<w:document ` + nsDecl + `><w:background w:color="FF0000"><v:background><v:fill type="tile"/></v:background></w:background><w:body><w:p/></w:body></w:document>`
	const missing = "a picture whose part is missing is left out"
	for name, tc := range map[string]struct {
		body  string
		parts map[string]string
		code  warn.Code
		want  string
		says  bool
	}{
		"picture":     {pic, nil, warn.PictureMissing, missing, true},
		"rels":        {pic, map[string]string{"word/_rels/document.xml.rels": "<Rel"}, warn.PartMalformed, "the relationships of word/document.xml do not parse; the parts they lead to are left out: ", true},
		"header rels": {`<w:p/><w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/></w:sectPr>`, map[string]string{"word/header1.xml": `<w:hdr ` + nsDecl + `>` + pic + `</w:hdr>`, "word/_rels/header1.xml.rels": "<Rel"}, warn.PartMalformed, "the relationships of word/header1.xml do not parse", true},
		"empty tile":  {"", map[string]string{"word/document.xml": tiled}, warn.PictureMissing, missing, false},
	} {
		files := pkgFiles(tc.body, tc.parts)
		for n, data := range tc.parts {
			files[n] = data
		}
		doc := convertBytes(t, zipFiles(t, files), office.Options{})
		if says := slices.ContainsFunc(doc.Warnings, func(w typeset.Warning) bool {
			return w.Code == tc.code && w.Effect == warn.Omitted && strings.HasPrefix(w.Message, tc.want)
		}); says != tc.says {
			t.Errorf("%s: warnings %+v, want %q: %v", name, doc.Warnings, tc.want, tc.says)
		}
	}
}
