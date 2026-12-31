package odt

import (
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// smallPage is a page layout of width by height with margins of 5 points, its
// pages numbered in lower Roman, and the header or footer style band.
func smallPage(width, height, band string) string {
	return `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="` + width + `" fo:page-height="` + height + `" fo:margin="5pt" style:num-format="i"/>` + band + `</style:page-layout>`
}

// TestConvert_IndexPagesUnsettled reports an index whose entry takes a second
// line for page viii, which moves its heading to page ix, and one line for ix,
// which moves it back.
func TestConvert_IndexPagesUnsettled(t *testing.T) {
	toc := `<text:table-of-content text:name="T"><text:table-of-content-source text:outline-level="1"><text:index-title-template>C</text:index-title-template>` +
		`<text:table-of-content-entry-template text:outline-level="1"><text:index-entry-text/><text:index-entry-span> </text:index-entry-span><text:index-entry-page-number/></text:table-of-content-entry-template>` +
		`</text:table-of-content-source><text:index-body><text:p>stale</text:p></text:index-body></text:table-of-content>`
	auto := `<style:style style:name="Start" style:family="paragraph" style:master-page-name="Standard"><style:paragraph-properties style:page-number="7"/></style:style>`
	masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"/>`
	body := `<text:p text:style-name="Start">s</text:p>` + toc + strings.Repeat(`<text:p>x</text:p>`, 5) + `<text:h text:outline-level="1">Heading words</text:h><text:p>y</text:p>`
	for width, want := range map[string]bool{"96pt": true, "150pt": false} {
		doc := convertDoc(t, doc{autoStyles: smallPage(width, "85pt", ""), masters: masters, contentAuto: auto, body: body}.pack(t), office.Options{UpdateIndexes: true})
		if got := slices.ContainsFunc(doc.Warnings, func(w typeset.Warning) bool { return w.Message == office.IndexPagesMessage }); got != want {
			t.Errorf("page of %s: warnings %+v, want the index reported: %v", width, doc.Warnings, want)
		}
	}
}

// TestChapter_RoomSettles keeps the text above the footer of every page where
// the heading on the last line of a page makes its footer taller: the room it
// takes moves the heading to the next page, where the first needs it no more.
func TestChapter_RoomSettles(t *testing.T) {
	foot := `<style:footer-style><style:header-footer-properties fo:min-height="1pt" fo:margin-top="0pt"/></style:footer-style>`
	styles := `<style:style style:name="Big" style:family="paragraph"><style:text-properties fo:font-size="24pt"/></style:style>`
	masters := `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:footer><text:p text:style-name="Big"><text:chapter text:display="name" text:outline-level="1">A</text:chapter></text:p></style:footer></style:master-page>`
	for n := 5; n < 24; n++ {
		body := `<text:h text:outline-level="1">A</text:h>` + strings.Repeat(`<text:p>x</text:p>`, n) + `<text:h text:outline-level="1">A long heading</text:h>` + strings.Repeat(`<text:p>x</text:p>`, 12)
		doc := convertDoc(t, doc{styles: styles, autoStyles: smallPage("150pt", "150pt", foot), masters: masters, body: body}.pack(t), office.Options{})
		if len(doc.Warnings) != 0 {
			t.Errorf("%d lines: warnings %+v", n, doc.Warnings)
		}
		for i, pg := range doc.Pages {
			footer, text := 1e9, 0.0
			for _, l := range lines(pg) {
				if l.size > 20 {
					footer = min(footer, l.y)
				} else {
					text = max(text, l.y)
				}
			}
			if text > footer-20 {
				t.Errorf("%d lines, page %d: the text ends at %.1f, its footer starts at %.1f", n, i+1, text, footer)
			}
		}
	}
}
