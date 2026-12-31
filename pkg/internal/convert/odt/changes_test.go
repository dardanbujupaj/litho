package odt

import (
	"context"
	"encoding/xml"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/convert/office"
	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/layout"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// region returns a text:changed-region of id, kind and author, holding
// content after its change-info.
func region(id, kind, author, content string) string {
	return `<text:changed-region text:id="` + id + `"><text:` + kind + `><office:change-info><dc:creator>` + author +
		`</dc:creator><dc:date>2026-01-03T09:00:00</dc:date></office:change-info>` + content + `</text:` + kind + `></text:changed-region>`
}

// trackedRowStyle is a table row style whose changes are the row's own.
const trackedRowStyle = `<style:style style:name="R1" style:family="table-row"><style:table-row-properties loext:text-changes-only="false"/></style:style>`

// cell returns a table cell holding one paragraph of content.
func cell(content string) string {
	return `<table:table-cell office:value-type="string"><text:p>` + content + `</text:p></table:table-cell>`
}

func TestConvert_TrackedChangesViews(t *testing.T) {
	cases := []struct {
		name                       string
		regions, body, contentAuto string
		accepted, rejected, marked string
	}{
		{
			name:     "insertion",
			regions:  region("i", "insertion", "Ada", ""),
			body:     `<text:p>the <text:change-start text:change-id="i"/>quick <text:change-end text:change-id="i"/>fox</text:p>`,
			accepted: "the quick fox", rejected: "the fox", marked: "the quick fox",
		},
		{
			name:     "deletion",
			regions:  region("d", "deletion", "Ada", `<text:p>slow </text:p>`),
			body:     `<text:p>the <text:change text:change-id="d"/>fox</text:p>`,
			accepted: "the fox", rejected: "the slow fox", marked: "the slow fox",
		},
		{
			name:     "deletion inside a span",
			regions:  region("d", "deletion", "Ada", `<text:p>slow </text:p>`),
			body:     `<text:p><text:span>the <text:change text:change-id="d"/>fox</text:span></text:p>`,
			accepted: "the fox", rejected: "the slow fox", marked: "the slow fox",
		},
		{
			name:     "range deletion",
			regions:  region("d", "deletion", "Ada", ""),
			body:     `<text:p>the <text:change-start text:change-id="d"/>very <text:change-end text:change-id="d"/>end</text:p>`,
			accepted: "the end", rejected: "the very end", marked: "the very end",
		},
		{
			name:     "format change keeps the new formatting",
			regions:  region("f", "format-change", "Ada", ""),
			body:     `<text:p><text:change-start text:change-id="f"/>now<text:change-end text:change-id="f"/> bold</text:p>`,
			accepted: "now bold", rejected: "now bold", marked: "now bold",
		},
		{
			name:     "inserted paragraph break",
			regions:  region("i", "insertion", "Ada", ""),
			body:     `<text:p>first<text:change-start text:change-id="i"/></text:p><text:p><text:change-end text:change-id="i"/>second</text:p>`,
			accepted: "first\nsecond", rejected: "firstsecond", marked: "first\nsecond",
		},
		{
			name:     "deleted paragraph break",
			regions:  region("d", "deletion", "Ada", `<text:p/><text:p/>`),
			body:     `<text:p>first<text:change text:change-id="d"/>second</text:p>`,
			accepted: "firstsecond", rejected: "first\nsecond", marked: "first\nsecond",
		},
		{
			name:     "deleted whole paragraph",
			regions:  region("d", "deletion", "Ada", `<text:p>gone</text:p><text:p/>`),
			body:     `<text:p><text:change text:change-id="d"/>next</text:p>`,
			accepted: "next", rejected: "gone\nnext", marked: "gone\nnext",
		},
		{
			name:     "deleted paragraphs",
			regions:  region("d", "deletion", "Ada", `<text:p>a</text:p><text:p>middle</text:p><text:p>b</text:p>`),
			body:     `<text:p>x<text:change text:change-id="d"/>y</text:p>`,
			accepted: "xy", rejected: "xa\nmiddle\nby", marked: "xa\nmiddle\nby",
		},
		{
			name:     "inserted whole paragraph",
			regions:  region("i", "insertion", "Ada", ""),
			body:     `<text:p><text:change-start text:change-id="i"/>added</text:p><text:p><text:change-end text:change-id="i"/>next</text:p>`,
			accepted: "added\nnext", rejected: "next", marked: "added\nnext",
		},
		{
			name:    "deleted table",
			regions: region("d", "deletion", "Ada", ""),
			body: `<text:p>before<text:change-start text:change-id="d"/></text:p><table:table><table:table-column/><table:table-row>` +
				cell("cell") + `</table:table-row></table:table><text:p><text:change-end text:change-id="d"/>after</text:p>`,
			accepted: "beforeafter", rejected: "before\ncell\nafter", marked: "before\ncell\nafter",
		},
		{
			name: "tracked rows",
			regions: region("d1", "deletion", "Ada", "") + region("d2", "deletion", "Ada", "") +
				region("i1", "insertion", "Ada", "") + region("i2", "insertion", "Ada", ""),
			contentAuto: trackedRowStyle,
			body: `<table:table><table:table-column table:number-columns-repeated="2"/>` +
				`<table:table-row>` + cell("kept") + cell("kept") + `</table:table-row>` +
				`<table:table-row table:style-name="R1">` + cell(`<text:change-start text:change-id="d1"/>del<text:change-end text:change-id="d1"/>`) +
				cell(`<text:change-start text:change-id="d2"/>del<text:change-end text:change-id="d2"/>`) + `</table:table-row>` +
				`<table:table-row table:style-name="R1">` + cell(`<text:change-start text:change-id="i1"/>ins<text:change-end text:change-id="i1"/>`) +
				cell(`<text:change-start text:change-id="i2"/>ins<text:change-end text:change-id="i2"/>`) + `</table:table-row></table:table>`,
			accepted: "keptkept\ninsins", rejected: "keptkept\ndeldel", marked: "keptkept\ndeldel\ninsins",
		},
		{
			name:        "a row not tracked stays",
			regions:     region("d1", "deletion", "Ada", ""),
			contentAuto: trackedRowStyle,
			body: `<table:table><table:table-column table:number-columns-repeated="2"/>` +
				`<table:table-row table:style-name="R1">` + cell(`<text:change-start text:change-id="d1"/>del<text:change-end text:change-id="d1"/>`) +
				cell("kept") + `</table:table-row></table:table>`,
			accepted: "kept", rejected: "delkept", marked: "delkept",
		},
		{
			name:     "unknown change ids are ignored",
			regions:  region("d", "deletion", "Ada", `<text:p>x</text:p>`),
			body:     `<text:p>a<text:change text:change-id="nope"/><text:change-start text:change-id="nope"/>b</text:p>`,
			accepted: "ab", rejected: "ab", marked: "ab",
		},
	}
	for _, tc := range cases {
		for _, v := range []struct {
			view models.TrackedChanges
			want string
		}{{models.TrackedChangesAccepted, tc.accepted}, {models.TrackedChangesRejected, tc.rejected}, {models.TrackedChangesMarked, tc.marked}} {
			t.Run(tc.name+"/"+[]string{"accepted", "rejected", "marked"}[v.view], func(t *testing.T) {
				d := doc{contentAuto: tc.contentAuto, body: `<text:tracked-changes>` + tc.regions + `</text:tracked-changes>` + tc.body}
				res := convertDoc(t, d.pack(t), office.Options{TrackedChanges: v.view})
				if got := docText(res); got != v.want {
					t.Errorf("text = %q, want %q", got, v.want)
				}
			})
		}
	}
}

// markedTree returns the layout tree of the marked view of body, the
// automatic styles contentAuto in force.
func markedTree(t *testing.T, regions, body, contentAuto string) *layout.Node {
	t.Helper()
	b := newTestBuilder(t, doc{contentAuto: contentAuto, body: `<text:tracked-changes>` + regions + `</text:tracked-changes>` + body})
	el := odfBody(b)
	marks, err := resolveChanges(context.Background(), el, models.TrackedChangesMarked, b.rowTracked)
	if err != nil {
		t.Fatal(err)
	}
	b.changeMarks = marks
	root, _ := b.document(el)
	return root
}

// markedRuns returns the text runs of the marked view of body, with the
// colour and decoration of each.
func markedRuns(t *testing.T, regions, body string) map[string]*css.Style {
	t.Helper()
	root := markedTree(t, regions, body, "")
	out := map[string]*css.Style{}
	walkNodes(root, func(n *layout.Node) {
		if n.Kind == layout.Text {
			out[strings.TrimSpace(n.Text)] = n.Style
		}
	})
	return out
}

func TestConvert_TrackedChangesMarks(t *testing.T) {
	regions := region("a", "insertion", "Ada", "") + region("g", "insertion", "Grace", "") +
		region("d", "deletion", "Grace", `<text:p>gone</text:p>`) + region("f", "format-change", "Ada", "")
	body := `<text:p>plain <text:change-start text:change-id="a"/>ada<text:change-end text:change-id="a"/> ` +
		`<text:change-start text:change-id="g"/>grace<text:change-end text:change-id="g"/> <text:change text:change-id="d"/> ` +
		`<text:change-start text:change-id="f"/>formatted<text:change-end text:change-id="f"/></text:p>`
	got := markedRuns(t, regions, body)
	cases := []struct {
		text  string
		deco  css.TextDecoration
		color css.Color
	}{
		{"ada", css.Underline, office.RGB(office.AuthorColor(0))},
		{"grace", css.Underline, office.RGB(office.AuthorColor(1))},
		{"gone", css.LineThrough, office.RGB(office.AuthorColor(1))},
	}
	for _, tc := range cases {
		st := got[tc.text]
		if st == nil {
			t.Fatalf("no run %q in %v", tc.text, got)
		}
		if st.TextDecoration != tc.deco || st.Color != tc.color || st.TextDecorationColor != tc.color {
			t.Errorf("%q: decoration %v in %v, text %v; want %v in %v", tc.text, st.TextDecoration, st.TextDecorationColor, st.Color, tc.deco, tc.color)
		}
	}
	if st := got["plain"]; st == nil || st.TextDecoration != 0 || st.FontWeight != 400 {
		t.Errorf("plain is marked: %+v", st)
	}
	if st := got["formatted"]; st == nil || st.TextDecoration != 0 || st.FontWeight != 700 || st.Color != office.RGB(office.AuthorColor(0)) {
		t.Errorf("formatted: decoration %v, weight %d, colour %v; want none, bold, the first author's", st.TextDecoration, st.FontWeight, st.Color)
	}
}

// TestConvert_TrackedChangesBars marks for a change bar every run a
// change spans and an empty node at each change mark, and nothing in
// the other views.
func TestConvert_TrackedChangesBars(t *testing.T) {
	regions := region("i", "insertion", "Ada", "") + region("d", "deletion", "Ada", `<text:p>gone</text:p>`) +
		region("f", "format-change", "Ada", "")
	body := `<text:p>plain <text:change-start text:change-id="i"/>added<text:change-end text:change-id="i"/>` +
		` <text:change text:change-id="d"/> <text:change-start text:change-id="f"/>formatted<text:change-end text:change-id="f"/></text:p>` +
		`<text:p>split<text:change-start text:change-id="i"/></text:p><text:p><text:change-end text:change-id="i"/>after</text:p>`
	var bars []string
	walkNodes(markedTree(t, regions, body, ""), func(n *layout.Node) {
		if !n.ChangeBar {
			return
		}
		s := ""
		walkNodes(n, func(k *layout.Node) { s += k.Text })
		bars = append(bars, "["+s+"]")
	})
	if got, want := strings.Join(bars, ""), "[][added][][][gone][][][formatted][][][]"; got != want {
		t.Errorf("marked for a bar %s, want %s", got, want)
	}
	b := newTestBuilder(t, doc{body: `<text:tracked-changes>` + regions + `</text:tracked-changes>` + body})
	el := odfBody(b)
	if _, err := resolveChanges(context.Background(), el, models.TrackedChangesAccepted, b.rowTracked); err != nil {
		t.Fatal(err)
	}
	root, _ := b.document(el)
	walkNodes(root, func(n *layout.Node) {
		if n.ChangeBar {
			t.Errorf("the accepted view marks %+v for a bar", n)
		}
	})
}

// TestConvert_TrackedChangesRowFill draws a tracked row an insertion or a
// deletion covers, and every row of a table a change holds, on the
// marked view's ground, over its cells' own.
func TestConvert_TrackedChangesRowFill(t *testing.T) {
	cell := func(s string) string {
		return `<table:table-cell table:style-name="C1"><text:p>` + s + `</text:p></table:table-cell>`
	}
	span := func(id string) string {
		return `<text:change-start text:change-id="` + id + `"/>x<text:change-end text:change-id="` + id + `"/>`
	}
	regions := region("i1", "insertion", "Ada", "") + region("i2", "insertion", "Grace", "") +
		region("d1", "deletion", "Ada", "") + region("u", "insertion", "Ada", "") + region("t", "insertion", "Ada", "")
	auto := trackedRowStyle + `<style:style style:name="C1" style:family="table-cell"><style:table-cell-properties fo:background-color="#ffff00"/></style:style>`
	body := `<table:table><table:table-column table:number-columns-repeated="2"/>` +
		`<table:table-row>` + cell("kept") + cell("kept") + `</table:table-row>` +
		`<table:table-row table:style-name="R1">` + cell(span("i1")) + cell(span("i2")) + `</table:table-row>` +
		`<table:table-row table:style-name="R1">` + cell(span("d1")) + cell(span("d1")) + `</table:table-row>` +
		`<table:table-row>` + cell(span("u")) + cell(span("u")) + `</table:table-row></table:table>` +
		`<text:p>before<text:change-start text:change-id="t"/></text:p>` +
		`<table:table><table:table-column/><table:table-row>` + cell("in") + `</table:table-row></table:table>` +
		`<text:p><text:change-end text:change-id="t"/>after</text:p>`
	yellow := css.Color{R: 1, G: 1, A: 1}
	ins, del := office.RGB(office.RowInsertedFill), office.RGB(office.RowDeletedFill)
	want := []struct{ row, cell css.Color }{
		{css.Transparent, yellow}, {ins, css.Transparent}, {del, css.Transparent}, {css.Transparent, yellow}, {ins, css.Transparent},
	}
	var rows []*layout.Node
	walkNodes(markedTree(t, regions, body, auto), func(n *layout.Node) {
		if n.Role == "TR" {
			rows = append(rows, n)
		}
	})
	if len(rows) != len(want) {
		t.Fatalf("%d rows, want %d", len(rows), len(want))
	}
	for i, r := range rows {
		if r.Style.BackgroundColor != want[i].row || r.Children[0].Style.BackgroundColor != want[i].cell {
			t.Errorf("row %d: ground %v, cell %v; want %v, %v", i, r.Style.BackgroundColor, r.Children[0].Style.BackgroundColor, want[i].row, want[i].cell)
		}
	}
}

func TestConvert_TrackedChangesAuthorsCycle(t *testing.T) {
	var regions, body strings.Builder
	for i := range 9 + 1 {
		id := string(rune('a' + i))
		regions.WriteString(region(id, "insertion", "Author "+id, ""))
		body.WriteString(`<text:p><text:change-start text:change-id="` + id + `"/>run` + id + `<text:change-end text:change-id="` + id + `"/></text:p>`)
	}
	got := markedRuns(t, regions.String(), body.String())
	if c := got["runa"].Color; c != office.RGB(office.AuthorColor(0)) {
		t.Errorf("first author %v, want %v", c, office.RGB(office.AuthorColor(0)))
	}
	if c := got["run"+string(rune('a'+9))].Color; c != office.RGB(office.AuthorColor(0)) {
		t.Errorf("tenth author %v, want the first colour %v", c, office.RGB(office.AuthorColor(0)))
	}
}

func TestResolveChanges_KeepsTheSpaceASplitPutsFirst(t *testing.T) {
	for _, view := range []models.TrackedChanges{models.TrackedChangesRejected, models.TrackedChangesMarked} {
		b := newTestBuilder(t, doc{body: `<text:tracked-changes>` + region("d", "deletion", "Ada", `<text:p/><text:p/>`) +
			`</text:tracked-changes><text:p>first<text:change text:change-id="d"/> second</text:p>`})
		el := odfBody(b)
		if _, err := resolveChanges(context.Background(), el, view, b.rowTracked); err != nil {
			t.Fatal(err)
		}
		ps := el.All(odf.NSText, "p")
		if len(ps) != 2 {
			t.Fatalf("view %d: %d paragraphs, want 2", view, len(ps))
		}
		var kinds []string
		for _, k := range ps[1].Children {
			if k.IsText() {
				kinds = append(kinds, "text:"+k.Text)
			} else {
				kinds = append(kinds, k.Name.Local)
			}
		}
		if got := strings.Join(kinds, ","); !strings.Contains(got, "s,text:second") {
			t.Errorf("view %d: second paragraph %s, want a text:s before %q", view, got, "second")
		}
	}
}

// TestConvert_TrackedChangesMoves draws a deletion and an insertion of
// one author and the same text as moved text, doubly in green.
func TestConvert_TrackedChangesMoves(t *testing.T) {
	regions := region("d", "deletion", "Ada", `<text:p>abc<text:s/>de</text:p>`) + region("i", "insertion", "Ada", "") +
		region("x", "deletion", "Grace", `<text:p>other words</text:p>`) + region("y", "insertion", "Ada", "")
	body := `<text:p>from <text:change text:change-id="d"/>|<text:change text:change-id="x"/>|</text:p>` +
		`<text:p>to <text:change-start text:change-id="i"/> abc de<text:change-end text:change-id="i"/>|` +
		`<text:change-start text:change-id="y"/>other words<text:change-end text:change-id="y"/></text:p>`
	got := markedRuns(t, regions, body)
	green := office.RGB(office.MovedColor)
	for _, tc := range []struct {
		text  string
		deco  css.TextDecoration
		style css.DecorationStyle
		color css.Color
	}{
		{"abc", css.LineThrough, css.DecorationDouble, green},
		{"abc de", css.Underline, css.DecorationDouble, green},
		{"other words", css.Underline, css.DecorationSolid, office.RGB(office.AuthorColor(0))},
	} {
		st := got[tc.text]
		if st == nil {
			t.Fatalf("no run %q in %v", tc.text, got)
		}
		if st.TextDecoration != tc.deco || st.TextDecorationStyle != tc.style || st.Color != tc.color {
			t.Errorf("%q: decoration %v (%v) in %v; want %v (%v) in %v", tc.text, st.TextDecoration, st.TextDecorationStyle, st.Color, tc.deco, tc.style, tc.color)
		}
	}
}

// TestChangeMark_Open keeps the changes open in the order they opened,
// whatever the order they close in.
func TestChangeMark_Open(t *testing.T) {
	t.Parallel()
	b := &builder{changeMarks: map[string]changeMark{"a": {}, "b": {}, "c": {}}}
	for _, step := range []struct{ mark, id, last string }{
		{"change-start", "a", "a"},
		{"change-start", "b", "b"},
		{"change-start", "c", "c"},
		{"change-end", "b", "c"},
		{"change-end", "c", "a"},
		{"change-start", "a", "a"},
		{"change-end", "x", "a"},
		{"change-end", "a", ""},
		{"change-end", "a", ""},
	} {
		b.changeMark(&odf.Element{Name: xmlName(odf.NSText, step.mark), Attr: []xml.Attr{xmlAttr(odf.NSText, "change-id", step.id)}})
		last := ""
		if n := len(b.openChanges); n > 0 {
			last = b.openChanges[n-1]
		}
		if last != step.last {
			t.Fatalf("after %s of %s: %q is open last, want %q", step.mark, step.id, last, step.last)
		}
	}
}

// allocated returns the bytes f allocates. A test that calls it does not
// run in parallel, so that the count is f's own.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestResolveChanges_CostFollowsTheChanges keeps the views from copying a
// paragraph, or the body, once a change.
func TestResolveChanges_CostFollowsTheChanges(t *testing.T) {
	const n = 4000
	shapes := []struct {
		name, kind, content, open, change, close string
		view                                     models.TrackedChanges
	}{
		{"text put back in a paragraph", "deletion", "<text:p>x</text:p>", "<text:p>", `a<text:change text:change-id="ID"/>`, "</text:p>", models.TrackedChangesMarked},
		{"paragraphs put back", "deletion", "<text:p>x</text:p><text:p>y</text:p>", "<text:p>", `a <text:change text:change-id="ID"/>`, "</text:p>", models.TrackedChangesMarked},
		{"text cut from a paragraph", "insertion", "", "<text:p>", `a<text:change-start text:change-id="ID"/>b<text:change-end text:change-id="ID"/>`, "</text:p>", models.TrackedChangesRejected},
		{"paragraph breaks cut", "insertion", "", "", `<text:p>a<text:change-start text:change-id="ID"/>b</text:p><text:p>c<text:change-end text:change-id="ID"/>d</text:p>`, "", models.TrackedChangesRejected},
	}
	for _, s := range shapes {
		var regions, body strings.Builder
		for i := range n {
			id := "c" + strconv.Itoa(i)
			regions.WriteString(region(id, s.kind, "A", s.content))
			body.WriteString(strings.ReplaceAll(s.change, "ID", id))
		}
		b := newTestBuilder(t, doc{body: "<text:tracked-changes>" + regions.String() + "</text:tracked-changes>" + s.open + body.String() + s.close})
		el := odfBody(b)
		got := allocated(func() {
			if _, err := resolveChanges(context.Background(), el, s.view, b.rowTracked); err != nil {
				t.Fatal(err)
			}
		})
		if got > n*4096 {
			t.Errorf("%s: %d changes allocate %d bytes", s.name, n, got)
		}
	}
}

// A reference at the start of a paragraph a change cuts stays, though it is
// no text of its own.
func TestConvert_ReferenceBeforeACut(t *testing.T) {
	t.Parallel()
	body := `<text:tracked-changes>` + region("c1", "deletion", "A", "<text:p>foo</text:p><text:p>bar</text:p>") + `</text:tracked-changes>` +
		`<text:p><text:bookmark-ref text:ref-name="x">Section 2</text:bookmark-ref><text:change-start text:change-id="c1"/>foo</text:p><text:p>bar<text:change-end text:change-id="c1"/> rest</text:p>`
	if got, want := docText(convertDoc(t, doc{body: body}.flat(), office.Options{TrackedChanges: models.TrackedChangesAccepted})), "Section 2 rest"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// Text one change inserted and another deleted was not there before them:
// the rejected view leaves it out and the marked one shows it.
func TestConvert_InsertedThenDeleted(t *testing.T) {
	t.Parallel()
	body := `<text:tracked-changes><text:changed-region text:id="c1"><text:deletion><office:change-info><dc:creator>B</dc:creator></office:change-info><text:p>gone</text:p></text:deletion>` +
		`<text:insertion><office:change-info><dc:creator>A</dc:creator></office:change-info></text:insertion></text:changed-region></text:tracked-changes>` +
		`<text:p>x<text:change text:change-id="c1"/>y</text:p>`
	for view, want := range map[models.TrackedChanges]string{models.TrackedChangesRejected: "xy", models.TrackedChangesMarked: "xgoney"} {
		if got := docText(convertDoc(t, doc{body: body}.flat(), office.Options{TrackedChanges: view})); got != want {
			t.Errorf("view %v: %q, want %q", view, got, want)
		}
	}
}

// TestChanges_MarginReported reports the changes a header tracks where the
// view asks for another text than the header prints.
func TestChanges_MarginReported(t *testing.T) {
	tracked := func(kind string) string {
		return `<text:tracked-changes>` + region("c1", kind, "A", "") + `</text:tracked-changes>`
	}
	const span = `<text:p>a<text:change-start text:change-id="c1"/>b<text:change-end text:change-id="c1"/></text:p>`
	const point = `<text:p>a<text:change text:change-id="c1"/></text:p>`
	views := []models.TrackedChanges{models.TrackedChangesAccepted, models.TrackedChangesRejected, models.TrackedChangesMarked}
	for name, tc := range map[string]struct {
		header string
		want   [3]bool
	}{
		"none":             {`<text:p>a</text:p>`, [3]bool{}},
		"insertion":        {tracked("insertion") + span, [3]bool{false, true, true}},
		"deletion":         {tracked("deletion") + point, [3]bool{false, true, true}},
		"deletion in text": {tracked("deletion") + span, [3]bool{true, true, true}},
		"format":           {tracked("format-change") + span, [3]bool{false, false, true}},
	} {
		d := doc{
			autoStyles: `<style:page-layout style:name="pm1"><style:page-layout-properties fo:page-width="10cm" fo:page-height="10cm" fo:margin="1cm"/></style:page-layout>`,
			masters:    `<style:master-page style:name="Standard" style:page-layout-name="pm1"><style:header>` + tc.header + `</style:header></style:master-page>`,
			body:       `<text:p>x</text:p>`,
		}
		for i, view := range views {
			res := convertDoc(t, d.pack(t), office.Options{TrackedChanges: view})
			got := slices.ContainsFunc(res.Warnings, func(w typeset.Warning) bool {
				return w.Message == "the tracked changes of a header or footer are not applied"
			})
			if got != tc.want[i] {
				t.Errorf("%s, view %d: warnings %+v, want the changes reported: %v", name, view, res.Warnings, tc.want[i])
			}
		}
	}
}
