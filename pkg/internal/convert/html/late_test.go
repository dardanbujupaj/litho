package html

import (
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/typeset"
	"github.com/gotenberg/litho/pkg/models"
)

// TestLateCostsCoverWhatIsKept holds what [Late] charges to what it holds on
// the heap once the parts are laid out and their pages dropped.
func TestLateCostsCoverWhatIsKept(t *testing.T) {
	band := []Band{{HTML: `<p style="text-align: center"><span class="p"></span>/<span class="n"></span></p>`, CSS: `.p::before { content: counter(page) } .n::before { content: counter(pages) }`, Footer: true}}
	boxes := []string{`@page { @top-left { content: string(c) } @top-center { content: "a" } @top-right { content: counter(pages) } @bottom-left { content: counter(p) } @bottom-right { content: counter(page) } } p { counter-increment: p } h1 { string-set: c content() }`}
	page := `<div style="break-before: page">x</div>`
	for scenario, tc := range map[string]struct {
		parts int
		src   string
		o     Options
	}{
		"many parts under a band":    {300, "<p>x</p>", Options{Bands: band}},
		"many pages under a band":    {3, strings.Repeat(page, 1000), Options{Bands: band}},
		"many parts in margin boxes": {200, "<h1>x</h1><p>x</p>", Options{UserStylesheets: boxes}},
		"many counters and strings":  {3, strings.Repeat("<h1>x</h1><p>x</p>", 2000), Options{UserStylesheets: boxes}},
		"running elements":           {3, strings.Repeat(`<div class="r"><b>x</b></div><p>x</p>`, 2000), Options{UserStylesheets: []string{`.r { position: running(r) } @page { @top-left { content: element(r) counter(pages) } }`}}},
		"targets":                    {3, strings.Repeat(`<h2>x</h2>`, 2000) + `<p id="a">x</p>`, Options{UserStylesheets: []string{`@page { @top-left { content: target-text(url(#a)) counter(pages) } }`}}},
	} {
		t.Run(scenario, func(t *testing.T) {
			ctx, mem, done := limits.WithBudget(t.Context(), models.Limits{})
			defer done()
			shared, late := NewShared(testFonts(t)), &Late{}
			lay := func(l *Late) {
				before := mem.Passing()
				if _, _, err := ConvertPart(ctx, partDoc(t, tc.src), len(tc.src), tc.o, Part{Path: "c.xhtml", Shared: shared, Late: l}); err != nil {
					t.Fatal(err)
				}
				mem.Release(mem.Passing() - before)
			}
			lay(nil)
			charged, before := mem.Held(), liveHeap()
			for range tc.parts {
				lay(late)
			}
			held := liveHeap() - before
			charged = mem.Held() - charged
			t.Logf("%d parts hold %d bytes, charged %d", tc.parts, held, charged)
			if held > charged {
				t.Errorf("%d parts hold %d bytes, past the %d charged", tc.parts, held, charged)
			}
			runtime.KeepAlive(late)
			runtime.KeepAlive(shared)
		})
	}
}

func TestLate_DrawsWithThePageCountOfTheWhole(t *testing.T) {
	late := &Late{}
	o := Options{UserStylesheets: []string{`@page { @bottom-left { content: counter(page) " of " counter(pages) } }`}, MarginBottom: 72}
	out, _, err := ConvertPart(t.Context(), partDoc(t, "<p>x</p>"), 10, o, Part{Path: "c.xhtml", Shared: NewShared(testFonts(t)), Late: late})
	if err != nil {
		t.Fatal(err)
	}
	var held *typeset.Late
	for _, f := range out.Pages[0].Content {
		if g, ok := f.(*typeset.Group); ok && g.Late != nil {
			held = g.Late
		}
	}
	if held == nil || held.Draw != nil {
		t.Fatalf("late = %+v, want one that is not known yet", held)
	}
	late.Resolve(9, func(w typeset.Warning) { t.Errorf("warning %v", w) })
	frags, err := held.Draw(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := pageText(&typeset.Page{Content: frags}); !strings.Contains(got, "of 9") {
		t.Errorf("drawn %q, want the page count of the whole", got)
	}
}
