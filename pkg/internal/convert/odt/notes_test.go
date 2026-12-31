package odt

import (
	"slices"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
)

// TestSectionCollectsNotes locks that a section whose properties hold a
// notes configuration sets its footnotes after its text, not at the foot
// of the page (see [builder.sectionNotes]), under a separator drawn as
// the page's.
func TestSectionCollectsNotes(t *testing.T) {
	auto := `<style:style style:name="S1" style:family="section"><style:section-properties><text:notes-configuration text:note-class="footnote"/></style:section-properties></style:style>`
	note := `<text:note text:note-class="footnote"><text:note-citation>1</text:note-citation><text:note-body><text:p>NOTE</text:p></text:note-body></text:note>`
	for _, collect := range []bool{false, true} {
		style := ""
		if collect {
			style = ` text:style-name="S1"`
		}
		body := `<text:section text:name="A"` + style + `><text:p>Inside` + note + `</text:p></text:section><text:p>After</text:p>`
		pg := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{}).Pages[0]
		y := map[string]float64{}
		for _, r := range runs(pg) {
			y[strings.TrimSpace(r.text)] = r.y
		}
		if got := y["NOTE"] < y["After"]; got != collect {
			t.Errorf("collected %v: NOTE at %.2f, After at %.2f", collect, y["NOTE"], y["After"])
		}
		// Either separator is filled and its outline stroked at a
		// hairline, as Writer draws it (see [footnoteRule]).
		hairline := false
		for _, p := range paths(pg) {
			hairline = hairline || p.Stroke != nil && p.Stroke.Width == 0.1
		}
		if !hairline {
			t.Errorf("collected %v: no separator stroked at a hairline", collect)
		}
	}
}

// TestConvert_HangingNoteNumberKeepsTheLinePitch sets a note's number in
// its paragraph's hanging indent on a line of the paragraph's own height:
// notes of 10 pt lie as far apart as paragraphs of their style, under
// single and proportional line spacing.
//
// # Corpus evidence
//
//   - libreoffice/odt layout/abi11870-2.odt: LibreOffice prints the 10 pt
//     notes of a hanging indent and 150 % line spacing 20.5 pt apart, as
//     it prints such paragraphs.
func TestConvert_HangingNoteNumberKeepsTheLinePitch(t *testing.T) {
	for _, spacing := range []string{"", ` fo:line-height="150%"`} {
		styles := `<style:style style:name="Footnote" style:family="paragraph"><style:paragraph-properties fo:margin-left="0.6cm" fo:text-indent="-0.6cm"` + spacing + `/>` +
			`<style:text-properties fo:font-size="10pt"/></style:style>`
		note := func(n string) string {
			return `<text:note text:id="n` + n + `" text:note-class="footnote"><text:note-citation>` + n + `</text:note-citation><text:note-body><text:p text:style-name="Footnote">note</text:p></text:note-body></text:note>`
		}
		body := `<text:p>A` + note("1") + note("2") + `</text:p><text:p text:style-name="Footnote">para</text:p><text:p text:style-name="Footnote">para</text:p>`
		res := convertDoc(t, doc{styles: styles, body: body}.pack(t), office.Options{})
		var notes, paras []float64
		for _, l := range lines(res.Pages[0]) {
			switch {
			case strings.HasSuffix(l.text, "note"):
				notes = append(notes, l.y)
			case l.text == "para":
				paras = append(paras, l.y)
			}
		}
		if len(notes) != 2 || len(paras) != 2 {
			t.Fatalf("spacing %q: notes at %v, paragraphs at %v", spacing, notes, paras)
		}
		if got, want := notes[1]-notes[0], paras[1]-paras[0]; !near(got, want, 0.01) {
			t.Errorf("spacing %q: notes %.2f apart, paragraphs %.2f", spacing, got, want)
		}
	}
}

// TestConvert_HiddenBookmarkHidesItsText prints nothing of the text a
// hidden bookmark of no condition spans, the bookmarks around it
// printing theirs.
func TestConvert_HiddenBookmarkHidesItsText(t *testing.T) {
	lo := `xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0" `
	body := `<text:p>A<text:bookmark-start text:name="out"/>B<text:bookmark-start ` + lo + `text:name="in" loext:hidden="true" loext:condition=""/>C<text:span>D</text:span><text:bookmark-end text:name="in"/>E<text:bookmark-end text:name="out"/>F` +
		`<text:bookmark-start ` + lo + `text:name="cond" loext:hidden="true" loext:condition="x EQ 1"/>G<text:bookmark-end text:name="cond"/></text:p>`
	res := convertDoc(t, doc{body: body}.pack(t), office.Options{})
	if got := pageText(res.Pages[0]); got != "ABEFG" {
		t.Errorf("text %q, want %q", got, "ABEFG")
	}
}

// TestConvert_LastNoteLineEndsOnTheBody leaves the room a proportional
// line spacing adds below a page's last note line out of the footnote
// area: the line's glyphs end where they end at single spacing, on the
// body's bottom, the room hanging below it (see layout.writerNoteSlack).
//
// # Corpus evidence
//
//   - libreoffice/odt layout/abi11870-2.odt: LibreOffice prints a page's
//     last note, 10 pt at 150 % line spacing, 6.8 pt lower than a note
//     area holding that room.
func TestConvert_LastNoteLineEndsOnTheBody(t *testing.T) {
	last := map[string]float64{}
	for _, spacing := range []string{"", ` fo:line-height="150%"`} {
		styles := `<style:style style:name="Footnote" style:family="paragraph"><style:paragraph-properties` + spacing + `/>` +
			`<style:text-properties fo:font-size="10pt"/></style:style>`
		body := `<text:p>A<text:note text:id="n1" text:note-class="footnote"><text:note-citation>1</text:note-citation><text:note-body><text:p text:style-name="Footnote">note</text:p></text:note-body></text:note></text:p>`
		res := convertDoc(t, doc{styles: styles, body: body}.pack(t), office.Options{})
		for _, l := range lines(res.Pages[0]) {
			if strings.HasSuffix(l.text, "note") {
				last[spacing] = l.y
			}
		}
	}
	if len(last) != 2 || !near(last[""], last[` fo:line-height="150%"`], 0.01) {
		t.Errorf("last note line at %v, want one baseline whatever the spacing", last)
	}
}

// footnoteText returns a footnote of the body text s, its citation cit.
func footnoteText(cit, s string) string {
	return `<text:note text:note-class="footnote"><text:note-citation>` + cit + `</text:note-citation><text:note-body><text:p>` + s + `</text:p></text:note-body></text:note>`
}

// A note's number follows text of another script: its digits take that
// script, and the call keeps its note.
func TestConvert_NoteAfterOtherScriptKeepsItsBody(t *testing.T) {
	rtl := `<style:style style:name="R" style:family="paragraph"><style:paragraph-properties style:writing-mode="rl-tb"/></style:style>`
	for name, para := range map[string]string{
		"after Han text":          `<text:p>漢字` + footnoteText("1", "BODY") + `</text:p>`,
		"a right-to-left one":     `<text:p text:style-name="R">של` + footnoteText("1", "BODY") + `</text:p>`,
		"an endnote after Arabic": `<text:p>عر` + strings.ReplaceAll(footnoteText("1", "BODY"), `"footnote"`, `"endnote"`) + `</text:p>`,
	} {
		res := convertDoc(t, doc{contentAuto: rtl, body: para}.pack(t), office.Options{})
		if got := docText(res); !strings.Contains(got, "BODY") {
			t.Errorf("%s: %q, want the note's body", name, got)
		}
	}
}

// A note cited in hidden text prints neither its number nor its body.
func TestConvert_NoteInHiddenTextPrintsNothing(t *testing.T) {
	auto := `<style:style style:name="H" style:family="text"><style:text-properties text:display="none"/></style:style>`
	body := `<text:p>a<text:span text:style-name="H">hid` + footnoteText("7", "BODY") + `</text:span>b</text:p>`
	res := convertDoc(t, doc{contentAuto: auto, body: body}.pack(t), office.Options{})
	if got := docText(res); got != "ab" {
		t.Errorf("text %q, want %q", got, "ab")
	}
}

// A note is laid out away from its call: its text and its number take
// nothing of the calling paragraph's background or the calling cell's
// style.
func TestNote_TakesNothingOfItsCaller(t *testing.T) {
	auto := `<style:style style:name="Dk" style:family="paragraph"><style:paragraph-properties fo:background-color="#000000"/></style:style>` +
		`<style:style style:name="C" style:family="table-cell"><style:text-properties fo:font-weight="bold"/></style:style>`
	note := strings.Replace(footnoteText("1", "BODY"), "<text:p>", `<text:p text:style-name="Standard">`, 1)
	for name, body := range map[string]string{
		"a dark paragraph": `<text:p text:style-name="Dk">a` + note + `</text:p>`,
		"a bold cell": `<table:table><table:table-column/><table:table-row><table:table-cell table:style-name="C"><text:p>c` +
			note + `</text:p></table:table-cell></table:table-row></table:table>`,
	} {
		b := newTestBuilder(t, doc{contentAuto: auto, body: body})
		notes := 0
		for _, n := range b.blocks(odfBody(b), blockCtx{}) {
			walkNodes(n, func(n *layout.Node) {
				walkNodes(n.Footnote, func(m *layout.Node) {
					if m.Kind != layout.Text {
						return
					}
					notes++
					if m.Style.Color != (css.Color{A: 1}) || m.Style.FontWeight != 400 {
						t.Errorf("%s: note text %q in colour %v, weight %d; want black, 400", name, m.Text, m.Style.Color, m.Style.FontWeight)
					}
				})
			})
		}
		if notes != 2 {
			t.Errorf("%s: %d texts in the note, want its number and its body", name, notes)
		}
	}
}

// The paragraph style of the notes resolves once, however many there are.
func TestNote_ParagraphStyleResolvedOnce(t *testing.T) {
	b := newTestBuilder(t, doc{body: `<text:p>` + strings.Repeat(footnoteText("1", "n"), 20) + `</text:p>`})
	b.blocks(odfBody(b), blockCtx{})
	if b.resolved != 2 {
		t.Errorf("%d paragraph styles resolved, want 2", b.resolved)
	}
}

// The paragraphs of a note called from a table cell keep their widows and
// orphans: the note is not in the cell.
func TestNote_FromACellKeepsLineControl(t *testing.T) {
	auto := `<style:style style:name="W" style:family="paragraph"><style:paragraph-properties fo:widows="3"/></style:style>`
	note := strings.Replace(footnoteText("1", "BODY"), "<text:p>", `<text:p text:style-name="W">`, 1)
	body := `<table:table><table:table-column/><table:table-row><table:table-cell><text:p>a` + note + `</text:p></table:table-cell></table:table-row></table:table>`
	b := newTestBuilder(t, doc{contentAuto: auto, body: body})
	var widows []int
	for _, n := range b.blocks(odfBody(b), blockCtx{}) {
		walkNodes(n, func(n *layout.Node) {
			walkNodes(n.Footnote, func(m *layout.Node) {
				if m.Role == "P" {
					widows = append(widows, m.Style.Widows)
				}
			})
		})
	}
	if !slices.Equal(widows, []int{3}) {
		t.Errorf("widows %v, want [3]", widows)
	}
}
