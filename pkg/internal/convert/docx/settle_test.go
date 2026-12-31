package docx

import (
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// tightLine is a paragraph of s in style, the default one when empty, with no
// space around it.
func tightLine(style, s string) string {
	if style != "" {
		style = `<w:pStyle w:val="` + style + `"/>`
	}
	return `<w:p><w:pPr>` + style + `<w:spacing w:before="0" w:after="0"/></w:pPr><w:r><w:t>` + s + `</w:t></w:r></w:p>`
}

// TestConvert_IndexPagesUnsettled reports an index whose entry takes a second
// line for page viii, which moves its heading to page ix, and one line for ix,
// which moves it back.
func TestConvert_IndexPagesUnsettled(t *testing.T) {
	t.Parallel()
	toc := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> TOC \o "1-1" \p " " </w:instrText></w:r>` +
		`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>Stale</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	for width, want := range map[string]bool{"1800": true, "3000": false} {
		body := toc + strings.Repeat(tightLine("", "x"), 8) + tightLine("Heading1", "Heading words") + tightLine("", "y") +
			`<w:sectPr><w:pgSz w:w="` + width + `" w:h="1700"/><w:pgMar w:top="100" w:right="100" w:bottom="100" w:left="100" w:header="0" w:footer="0" w:gutter="0"/><w:pgNumType w:fmt="lowerRoman" w:start="7"/></w:sectPr>`
		doc := convertBytes(t, docx(t, body, map[string]string{"word/styles.xml": tocStyles}), office.Options{UpdateIndexes: true})
		if got := slices.ContainsFunc(doc.Warnings, func(w typeset.Warning) bool { return w.Message == office.IndexPagesMessage }); got != want {
			t.Errorf("page of %s: warnings %+v, want the index reported: %v", width, doc.Warnings, want)
		}
	}
}

// TestStyleRef_RoomSettles keeps the text below the header of every page where
// the heading on the last line of page 2 makes its header taller: the room it
// takes moves the heading to page 3, where page 2 needs it no more.
func TestStyleRef_RoomSettles(t *testing.T) {
	t.Parallel()
	big := `<w:r><w:rPr><w:sz w:val="48"/></w:rPr>`
	body := tightLine("Heading1", "A") + strings.Repeat(tightLine("", "x"), 14) + tightLine("Heading1", "A long heading") + strings.Repeat(tightLine("", "x"), 12) +
		`<w:sectPr><w:headerReference w:type="default" r:id="rIdheader1"/><w:pgSz w:w="3000" w:h="3000"/><w:pgMar w:top="200" w:right="100" w:bottom="100" w:left="100" w:header="100" w:footer="0" w:gutter="0"/></w:sectPr>`
	doc := convertBytes(t, docx(t, body, map[string]string{
		"word/styles.xml": styleRefStyles,
		"word/header1.xml": `<w:hdr ` + nsDecl + `><w:p><w:pPr><w:spacing w:before="0" w:after="0"/></w:pPr>` +
			strings.ReplaceAll(styleRefField(`STYLEREF "Heading 1"`), "<w:r>", big) + `</w:p></w:hdr>`,
	}), office.Options{})
	if len(doc.Warnings) != 0 {
		t.Errorf("warnings %+v", doc.Warnings)
	}
	for i, pg := range doc.Pages {
		head, text := 0.0, 1e9
		for _, pt := range placedTexts(pg.Content, 0) {
			if pt.text.Parent == nil {
				head = max(head, pt.y)
			} else {
				text = min(text, pt.y)
			}
		}
		if text < head+10 {
			t.Errorf("page %d: the text starts at %.1f, its header ends at %.1f", i+1, text, head)
		}
	}
}
