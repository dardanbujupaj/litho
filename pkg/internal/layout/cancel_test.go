package layout

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/css"
	"github.com/gotenberg/litho/pkg/internal/typeset"
)

// TestPaint_StopsSoonAfterCancel checks that painting a block of many
// boxes stops within a charge step of the display list once the context
// ends, rather than paint the rest of the flow: the context is cancelled
// while the first of 4,000 vector pictures is drawn, and fewer than a
// quarter of them are drawn.
//
// # Corpus evidence
//
//   - litho/stress html-bordered-spans: a cancel came back after up to
//     1,429 ms, most answered as a budget refusal; 26 ms at most after.
//   - litho/docx hostile-check-boxes: 114 ms at most before, 4.2 ms after.
func TestPaint_StopsSoonAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const n = 4000
	drawn := 0
	pic := &Picture{Width: px(4), Height: px(2), Vector: func(_ context.Context, r typeset.Rect) []typeset.Fragment {
		drawn++
		cancel()
		return []typeset.Fragment{&typeset.Path{Ops: typeset.RectOps(r), Fill: &typeset.Fill{Color: typeset.Color{R: 1, A: 1}}}}
	}}
	kids := make([]*Node, n)
	for i := range kids {
		kids[i] = &Node{Kind: Replaced, Style: sty(), Picture: pic}
	}
	_, err := Layout(ctx, doc(kids...), ahem(t), Options{Page: page(100, 10000)})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Layout: %v, want context.Canceled", err)
	}
	if drawn == 0 || drawn > n/4 {
		t.Errorf("%d of %d pictures drawn after the cancel, want under %d", drawn, n, n/4)
	}
}

// TestAssemble_StopsAtTheNextPage checks that assembling the pages stops at
// the page after the one the context ended on: the margin content of a
// page, which a word processor lays out anew on every page, is asked of
// one page of fifty.
//
// # Corpus evidence
//
//   - litho/docx hostile-styleref-flood: a cancel came back after up to
//     129 ms before, 3.4 ms at most after.
func TestAssemble_StopsAtTheNextPage(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	kids := make([]*Node, 50)
	for i := range kids {
		kids[i] = el(sty(height(30)))
	}
	asked := 0
	opts := Options{
		Page: page(20, 30),
		MarginContent: func(PageInfo, int) []typeset.Fragment {
			asked++
			cancel()
			return nil
		},
	}
	_, err := Layout(ctx, doc(kids...), ahem(t), opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Layout: %v, want context.Canceled", err)
	}
	if asked != 1 {
		t.Errorf("margin content asked of %d pages, want 1", asked)
	}
}

// TestEngine_LongStepsStopAfterCancel checks that the steps a large document
// spends on one box or one item of the display list stop once the context
// ends: collecting the inline content of a block of many lines, breaking the
// lines of a paragraph, and repeating a fixed box on every page.
//
// # Corpus evidence
//
//   - litho/stress html-fixed-box-pages: a cancel came back after up to
//     6.2 s before, 41 ms at most after.
//   - probe, html: 2 million lines of a pre block, 391 ms before, 34 ms
//     after.
func TestEngine_LongStepsStopAfterCancel(t *testing.T) {
	const lines = 4 * ctxCheckEvery
	run := func(root *Node, height float64) (*engine, *box, context.CancelFunc) {
		ctx, cancel := context.WithCancel(t.Context())
		pb := page(100, height)
		e, rb, err := layoutFlow(ctx, root, ahem(t), Options{Page: pb}, pb, nil, nil, css.HorizontalTB)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(e.release)
		return e, rb, cancel
	}

	pre := sty(func(s *css.Style) { s.WhiteSpace = css.Pre })
	e, rb, cancel := run(el(sty(), txt(pre, strings.Repeat("a\n", lines))), 100)
	b := rb
	for b.ifc == nil {
		b = b.kids[0]
	}
	b.ifc = nil
	cancel()
	if d := e.ifcOf(b); !errors.Is(e.err, context.Canceled) || len(d.paras) > ctxCheckEvery+1 {
		t.Errorf("collected %d of %d lines, error %v, want context.Canceled", len(d.paras), lines, e.err)
	}

	e, rb, cancel = run(el(sty(), txt(sty(), strings.Repeat("a ", lines))), 1<<20) // a single page
	b = rb
	for b.ifc == nil {
		b = b.kids[0]
	}
	cancel()
	if end := e.layoutInline(b, cblock{w: 20}, &bfc{}, 0, &marginState{}); !errors.Is(e.err, context.Canceled) || end > 2*b.h {
		t.Errorf("broke lines down to %g, the paragraph %g tall in lines five times as wide, error %v, want context.Canceled", end, b.h, e.err)
	}

	fixed := el(sty(func(s *css.Style) { s.Position = css.Fixed }, height(10), bg(css.Color{R: 1, A: 1})))
	e, rb, cancel = run(el(sty(), fixed, el(sty(height(5000)))), 100)
	disp, _, _ := e.paint(rb)
	cancel()
	n := e.pageCount(rb, disp)
	if pages := e.distribute(disp, 0, n, map[*typeset.StructElem]bool{}, map[typeset.Fragment]bool{}); !errors.Is(e.err, context.Canceled) || len(pages) > 1 {
		t.Errorf("placed items on %d of %d pages, error %v, want context.Canceled", len(pages), n, e.err)
	}
}
