package odt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/models"
)

// TestConvert_StopsAtTheRefusal builds no comment range, shape of a group or
// list box row past the one the budget refuses, each of a style of its own.
func TestConvert_StopsAtTheRefusal(t *testing.T) {
	var comments, options strings.Builder
	for range 15_000 {
		comments.WriteString(`x<office:annotation><dc:creator>A</dc:creator><text:p>note</text:p></office:annotation>`)
	}
	for i := range 60_000 {
		fmt.Fprintf(&options, `<form:option form:label="o%d"/>`, i)
	}
	const budget = 64 << 20
	for name, body := range map[string]string{
		"comments": `<text:p>` + comments.String() + `</text:p>`,
		"group":    `<text:p><draw:g>` + strings.Repeat(`<draw:rect svg:width="1cm" svg:height="1cm"><text:p>a</text:p></draw:rect>`, 15_000) + `</draw:g></text:p>`,
		"list box": `<office:forms xmlns:form="urn:oasis:names:tc:opendocument:xmlns:form:1.0"><form:form form:name="F"><form:listbox form:name="l" form:id="c1">` + options.String() + `</form:listbox></form:form></office:forms>` +
			`<text:p><draw:control text:anchor-type="as-char" svg:width="4cm" svg:height="1.6cm" draw:control="c1"/></text:p>`,
	} {
		t.Run(name, func(t *testing.T) {
			data := doc{body: body}.pack(t)
			ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: budget})
			defer done()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := Convert(ctx, bytes.NewReader(data), fixtureFonts(t), office.Options{Comments: models.CommentsAnnotations})
			runtime.ReadMemStats(&after)
			if !errors.Is(err, limits.ErrMemoryBudget) {
				t.Fatalf("Convert: %v, want the budget's refusal", err)
			}
			if got := after.TotalAlloc - before.TotalAlloc; got > 5*budget/2 {
				t.Errorf("allocated %d MiB before the refusal", got>>20)
			}
		})
	}
}

// TestMasterAt_FollowsNoFurtherThanAsked reads the master page of a page near
// the start of an instance without walking the thousands after it, and goes
// round a chain that comes back.
func TestMasterAt_FollowsNoFurtherThanAsked(t *testing.T) {
	const n = 1_000
	var masters strings.Builder
	masters.WriteString(`<style:master-page style:name="Standard" style:page-layout-name="pm1"/>`)
	for i := range n {
		// The last one leads back to the second.
		fmt.Fprintf(&masters, `<style:master-page style:name="M%d" style:page-layout-name="pm1" style:next-style-name="M%d"/>`, i, i%(n-1)+1)
	}
	b := newTestBuilder(t, doc{masters: masters.String(), autoStyles: `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm"/></style:page-layout>`, body: `<text:p>x</text:p>`})
	kept := 0
	for i := range n {
		m := b.styles.Master(fmt.Sprintf("M%d", i))
		if got, want := b.pages.masterAt(m, 1).Name, fmt.Sprintf("M%d", i%(n-1)+1); got != want {
			t.Fatalf("the master page after M%d is %s, want %s", i, got, want)
		}
		kept += len(b.pages.chains[m].pages)
	}
	if kept > 2*n {
		t.Errorf("%d master pages kept for the second page of %d chains", kept, n)
	}
	first := b.styles.Master("M0")
	for offset, want := range map[int]string{0: "M0", 1: "M1", n - 1: "M999", n: "M1", 2*n - 1: "M1", 2 * n: "M2"} {
		if got := b.pages.masterAt(first, offset).Name; got != want {
			t.Errorf("page %d after M0 shows %s, want %s", offset, got, want)
		}
	}
	if m := b.pages.masterAt(b.styles.Master("Standard"), 5); m.Name != "Standard" {
		t.Errorf("a master page that names no other is followed by %s", m.Name)
	}
}

// TestMasterOf_AfterALongList finds the master page that the first item of a
// list of any length names, and no later item's.
func TestMasterOf_AfterALongList(t *testing.T) {
	const auto = `<style:style style:name="L" style:family="paragraph" style:master-page-name="Land"/>`
	const masters = `<style:master-page style:name="Standard" style:page-layout-name="pm1"/><style:master-page style:name="Land" style:page-layout-name="pm1"/>`
	const layouts = `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="21cm" fo:page-height="29.7cm" fo:margin="2cm"/></style:page-layout>`
	first, plain := `<text:list-item><text:p text:style-name="L">i</text:p></text:list-item>`, `<text:list-item><text:p>i</text:p></text:list-item>`
	for name, tc := range map[string]struct {
		items string
		pages int
	}{
		"the first item": {first + strings.Repeat(plain, 200), 2},
		"the second":     {plain + first + strings.Repeat(plain, 200), 1},
	} {
		body := `<text:p>x</text:p><text:list>` + tc.items + `</text:list>`
		d := convertDoc(t, doc{masters: masters, autoStyles: layouts, contentAuto: auto, body: body}.pack(t), office.Options{})
		// 201 or 202 lines take four pages of their own.
		if first := strings.Count(pageText(d.Pages[0]), "i"); (first == 0) != (tc.pages == 2) {
			t.Errorf("%s names the master page: %d items on the first page", name, first)
		}
	}
}

// TestCellDataStyle_LongChain formats a cell by the data style that the far
// end of its style's chain names.
func TestCellDataStyle_LongChain(t *testing.T) {
	var styles strings.Builder
	styles.WriteString(`<style:style style:name="c0" style:family="table-cell" style:data-style-name="N1"/>`)
	const n = 100
	for i := 1; i < n; i++ {
		fmt.Fprintf(&styles, `<style:style style:name="c%d" style:family="table-cell" style:parent-style-name="c%d"/>`, i, i-1)
	}
	b := newTestBuilder(t, doc{styles: styles.String(), body: `<text:p>x</text:p>`})
	if got := b.cellDataStyle(fmt.Sprintf("c%d", n-1)); got != "N1" {
		t.Errorf("data style %q, want N1", got)
	}
}

// TestSpaces_RefusedBeforeTheyAreWritten refuses a run of spaces whose text
// the budget does not hold without making it.
func TestSpaces_RefusedBeforeTheyAreWritten(t *testing.T) {
	const budget = 64 << 20
	data := doc{body: `<text:p>a<text:s text:c="20000000"/>b</text:p>`}.pack(t)
	ctx, _, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: budget})
	defer done()
	var before, after runtime.MemStats
	fonts := fixtureFonts(t)
	runtime.ReadMemStats(&before)
	_, err := Convert(ctx, bytes.NewReader(data), fonts, office.Options{})
	runtime.ReadMemStats(&after)
	if limits.Field(err) != "MaxConvertMemoryBytes" {
		t.Fatalf("Convert: %v, want the budget's refusal", err)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
		t.Errorf("allocated %d MiB before the refusal", got>>20)
	}
}

// TestTabStops_ReadOnceAStyle reads the tab stops of a style once however
// many paragraphs of one indent use them.
func TestTabStops_ReadOnceAStyle(t *testing.T) {
	auto := `<style:style style:name="T" style:family="paragraph"><style:paragraph-properties><style:tab-stops><style:tab-stop style:position="3cm"/></style:tab-stops></style:paragraph-properties></style:style>`
	b := newTestBuilder(t, doc{contentAuto: auto, body: strings.Repeat(`<text:p text:style-name="T">a<text:tab/>b</text:p>`, 50)})
	b.document(odfBody(b))
	if b.err != nil || len(b.tabLists) != 1 {
		t.Errorf("%d lists of tab stops read, want 1; error %v", len(b.tabLists), b.err)
	}
	for k := range b.tabLists {
		if again := b.tabStops(k.stops, k.indent); len(again) != 1 {
			t.Errorf("%d stops, want 1", len(again))
		}
		if _, other := b.tabLists[tabListKey{&odf.Element{}, k.indent}]; other {
			t.Error("a list found under other stops")
		}
	}
}
