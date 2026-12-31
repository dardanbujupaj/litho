package sheet

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestMargins_LaidOutOnceUnlessThePageShows locks that the pages of a sheet
// share a header and a footer that show nothing of their page, each page
// variant its own, and that a page number still changes by page.
func TestMargins_LaidOutOnceUnlessThePageShows(t *testing.T) {
	doc := manyPages(300)
	hf := &doc.Sheets[0].HeaderFooter
	hf.DifferentFirst, hf.DifferentOddEven = true, true
	hf.First.Header = [3][]Span{{{Text: "First"}}}
	hf.Even.Header = [3][]Span{{{Text: "Even"}}, {{Field: FieldSheet}}}
	hf.Odd.Header = [3][]Span{{{Text: "Odd "}, {Field: FieldPage}}}
	b := newBuilder(t.Context(), doc, pinnedFonts(t), office.Options{})
	sp := b.planOf(t, 0, doc.Sheets[0])
	if len(sp.pages) < 6 {
		t.Fatalf("%d pages, want 6 or more", len(sp.pages))
	}
	var shown []string
	var laid [][]typeset.Fragment
	for i, p := range sp.pages[:6] {
		p.number = i + 1
		m := b.margins(p, i == 0, 6)
		laid = append(laid, m)
		shown = append(shown, strings.Join(texts(&typeset.Page{Content: m}), ""))
	}
	if want := []string{"First", "EvenOne", "Odd 3", "EvenOne", "Odd 5", "EvenOne"}; !slices.Equal(shown, want) {
		t.Errorf("the headers show %q, want %q", shown, want)
	}
	if &laid[1][0] != &laid[3][0] || &laid[1][0] != &laid[5][0] {
		t.Error("the header of the even pages is laid out again")
	}
}

// TestConvert_SharedMarginsHeldByThePagesThatShowThem locks that each page
// that shows a shared header is charged for its glyph runs: the pages handed
// over give back what they took, and no more.
func TestConvert_SharedMarginsHeldByThePagesThatShowThem(t *testing.T) {
	held := func(header string) int64 {
		doc := manyPages(300)
		doc.Sheets[0].HeaderFooter.Odd.Header = [3][]Span{{{Text: header}}}
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		defer done()
		if _, err := Convert(ctx, doc, pinnedFonts(t), office.Options{Sink: &pageSink{}}); err != nil {
			t.Fatal(err)
		}
		return mem.Held()
	}
	if with, without := held("A header on every page"), held(""); with != without {
		t.Errorf("%d bytes held after the conversion with a header, %d without", with, without)
	}
}
