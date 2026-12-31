package css

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/warn"
)

// rootPages resolves the @page rules of src for the document doc.
func rootPages(t *testing.T, doc, src string) *Resolver {
	t.Helper()
	r, err := resolverOf(t, src).ForRoot(t.Context(), byTag(parseHTML(t, doc), "html"), ComputeOptions{Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestForRoot_Descriptors checks which custom properties the descriptors
// of an @page rule read: those of the root element alone.
func TestForRoot_Descriptors(t *testing.T) {
	t.Parallel()
	const plain = `<html><body>x</body></html>`
	ten, zero := pts(10), Dimension{}
	for _, tt := range []struct {
		name, doc, src string
		want           Dimension
	}{
		{"root rule", plain, `:root { --m: 10pt } @page { margin: var(--m) }`, ten},
		{"longhand", plain, `:root { --m: 10pt } @page { margin-top: var(--m) }`, ten},
		{"style attribute", `<html style="--m: 10pt">`, `@page { margin: var(--m) }`, ten},
		{"rule after the page rule", plain, `@page { margin: var(--m) } html { --m: 10pt }`, ten},
		{"property of a property", plain, `:root { --n: 10pt; --m: var(--n) } @page { margin: var(--m) }`, ten},
		{"calc", plain, `:root { --m: 5pt } @page { margin: calc(2 * var(--m)) }`, ten},
		{"fallback", plain, `@page { margin: var(--m, 10pt) }`, ten},
		{"cycle takes the fallback", plain, `:root { --m: var(--n); --n: var(--m) } @page { margin: var(--m, 10pt) }`, ten},
		{"registered initial value", plain, `@property --m { syntax: "<length>"; inherits: false; initial-value: 10pt } @page { margin: var(--m) }`, ten},
		{"important wins", plain, `:root { --m: 10pt } @page { margin: var(--m) !important; margin: 3pt }`, ten},
		{"body is not read", plain, `body { --m: 3pt } @page { margin: var(--m, 10pt) }`, ten},
		{"page rule's own is not read", plain, `@page { --m: 3pt; margin: var(--m, 10pt) }`, ten},
		{"undefined takes the initial value", plain, `@page { margin: 3pt; margin: var(--m) }`, zero},
		{"invalid takes the initial value", plain, `:root { --m: red } @page { margin: 3pt; margin: var(--m) }`, zero},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ps := rootPages(t, tt.doc, tt.src).pageOf(t, PageSelector{})
			if got := ps.Margin[Top]; !dimEq(got, tt.want) && (got.Value != 0 || tt.want.Value != 0) {
				t.Errorf("margin-top %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestForRoot_PageStyle checks the size, the background and the margin
// boxes of pages styled by the root element's custom properties.
func TestForRoot_PageStyle(t *testing.T) {
	t.Parallel()
	r := rootPages(t, `<html><body>x</body></html>`, `
		:root { --w: 200pt; --ink: #ff0000; --t: "Title"; --s: 7pt }
		@page { size: var(--w) 100pt; background: var(--ink); @top-left { content: var(--t) counter(chapter); color: var(--ink); font-size: var(--s) } }
		@page wide { size: calc(2 * var(--w)) 100pt }
	`)
	ps := r.pageInOf(t, PageSelector{}, nil)
	if !near(ps.Width, 200) || !near(ps.Height, 100) {
		t.Errorf("page %v by %v, want 200 by 100", ps.Width, ps.Height)
	}
	if red := rgb(255, 0, 0); ps.Background == nil || !colorEq(ps.Background.BackgroundColor, red) {
		t.Errorf("background %+v, want red", ps.Background)
	}
	tl := ps.MarginBoxes[MarginTopLeft]
	if tl == nil || len(tl.Content.Items) != 2 || tl.Content.Items[0].Text != "Title" || !colorEq(tl.Color, rgb(255, 0, 0)) || !near(tl.FontSize, 7) {
		t.Errorf("top-left %+v, want a red 7pt Title and a counter", tl)
	}
	if got := r.MarginCounters(); !slices.Equal(got, []string{"chapter"}) {
		t.Errorf("counters %v, want chapter", got)
	}
	if wide := r.pageOf(t, PageSelector{Name: "wide"}); !near(wide.Width, 400) {
		t.Errorf("wide page %v, want 400", wide.Width)
	}
}

func TestForRoot_Warnings(t *testing.T) {
	t.Parallel()
	const doc = `<html><body>x</body></html>`
	if ws := rootPages(t, doc, `:root { --m: 1cm; --t: "x" } @page { margin: var(--m); @top-left { content: var(--t) } }`).warns; len(ws) != 0 {
		t.Errorf("warnings %v, want none", ws)
	}
	ws := rootPages(t, doc, `:root { --m: red } @page { margin: var(--m) }`).warns
	if !hasWarning(ws, warn.CSSInvalid, "@page margin is invalid after substitution") {
		t.Errorf("warnings %v, want the invalid margin", ws)
	}
	ws = mustParse(t, `@page { --m: 1cm; margin: 0 }`).Warnings()
	if !hasWarning(ws, warn.CSSUnsupported, `"--m" inside @page`) {
		t.Errorf("warnings %v, want the custom property inside @page", ws)
	}
}

// TestForRoot_Unchanged checks that @page rules without var() cost no
// second resolver, and that the first is left as it was.
func TestForRoot_Unchanged(t *testing.T) {
	t.Parallel()
	root := byTag(parseHTML(t, `<html style="--m: 10pt">`), "html")
	r := resolverOf(t, `@page { margin: 1pt }`)
	if got, err := r.ForRoot(t.Context(), root, ComputeOptions{}); err != nil || got != r {
		t.Errorf("ForRoot = %p, %v, want %p", got, err, r)
	}
	r = resolverOf(t, `@page { margin: 1pt } @page { margin: var(--m) }`)
	if _, err := r.ForRoot(t.Context(), root, ComputeOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := r.pageOf(t, PageSelector{}).Margin[Top]; !dimEq(got, pts(1)) {
		t.Errorf("margin of the first resolver %+v, want 1pt", got)
	}
}

func TestForRoot_StopsOnCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := resolverOf(t, `@page { margin: var(--m, 1pt) }`).ForRoot(ctx, parseHTML(t, `<p>x`), ComputeOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v, want context.Canceled", err)
	}
}
