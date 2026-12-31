package flatten

import (
	"errors"
	"fmt"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/core/document"
	"github.com/gotenberg/litho/pkg/internal/core/writer"
	"github.com/gotenberg/litho/pkg/internal/graphics"
	"github.com/gotenberg/litho/pkg/internal/graphics/content"
	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/render/page"
	"github.com/gotenberg/litho/pkg/internal/typography"
	"github.com/gotenberg/litho/pkg/models"
)

// formChain returns forms objects from object 7 up, each painting the next, the
// last drawing data.
func formChain(forms int, data string) []string {
	const dict = "/Type /XObject /Subtype /Form /BBox [0 0 100 100] /Resources << /Font << /F1 5 0 R >> /ExtGState << /GS1 6 0 R >> "
	var objs []string
	for i := 1; i < forms; i++ {
		objs = append(objs, stream(fmt.Sprintf("%s/XObject << /Fm %d 0 R >> >>", dict, 7+i), "/Fm Do"))
	}
	return append(objs, stream(dict+">>", data))
}

// TestFlattenReadsFormsAsDeepAsTheyDraw pins that the run reads the forms the
// renderer draws, deeper than MaxFormDepth: transparency one of them sets is
// flattened, and its text stays text.
func TestFlattenReadsFormsAsDeepAsTheyDraw(t *testing.T) {
	t.Parallel()
	const ink = "0 0 1 rg 10 10 50 50 re f "
	const text = "BT /F1 12 Tf 10 20 Td (Deep) Tj ET"
	for _, forms := range []int{limits.DefaultMaxFormDepth, limits.DefaultMaxFormDepth + 1, 100} {
		for _, tt := range []struct{ name, page, form string }{
			{"text under transparency", "/Fm Do q /GS1 gs 1 0 0 rg 5 5 60 60 re f Q", text},
			{"transparency", "/Fm Do", "/GS1 gs " + ink},
			{"both", "/Fm Do", "q /GS1 gs " + ink + "Q " + text},
		} {
			t.Run(fmt.Sprintf("%s, %d forms", tt.name, forms), func(t *testing.T) {
				t.Parallel()
				in := fixture{resources: "/XObject << /Fm 7 0 R >>", content: "0.9 1 0.9 rg 0 0 100 100 re f " + tt.page, objs: formChain(forms, tt.form)}.bytes()
				out, report := flattenBytes(t, in, Options{})
				if len(report.Pages) != 1 || report.Pages[0].Regions == 0 {
					t.Fatalf("report %+v, want the page composited", report)
				}
				if d := differing(renderAt(t, in, 72), renderAt(t, out, 72), 8); d > 0.01 {
					t.Errorf("%.2f%% of the pixels differ", 100*d)
				}
				if a, b := deepText(t, in), deepText(t, out); a != b {
					t.Errorf("text %q, want %q", b, a)
				}
			})
		}
	}
}

// TestFlattenRefusesFormsTooDeepToDraw pins that a page whose forms nest past
// what the renderer draws fails: what they paint cannot be read, transparency
// included.
func TestFlattenRefusesFormsTooDeepToDraw(t *testing.T) {
	t.Parallel()
	for forms, want := range map[int]error{limits.MaxFormDepthCeiling: nil, limits.MaxFormDepthCeiling + 1: page.ErrTooLarge} {
		in := fixture{resources: "/XObject << /Fm 7 0 R >>", content: "/Fm Do", objs: formChain(forms, "0 0 1 rg 10 10 50 50 re f")}.bytes()
		doc, pg := open(t, in)
		_, err := Document(t.Context(), writer.NewObjAllocator(doc.HighestObjectNumber(t.Context())), doc, []*document.Page{pg}, Options{})
		if !errors.Is(err, want) {
			t.Errorf("%d forms: %v, want %v", forms, err, want)
		}
	}
}

// deepText extracts the text of data's first page, its forms read to the
// deepest the renderer draws.
func deepText(t *testing.T, data []byte) string {
	t.Helper()
	doc, pg := open(t, data, document.WithLimits(models.Limits{MaxFormDepth: limits.MaxFormDepthCeiling}))
	ops, err := content.ParsePageContent(t.Context(), doc, pg.Dict)
	if err != nil {
		t.Fatal(err)
	}
	text, err := typography.ExtractText(t.Context(), doc, graphics.NewMachine([4]float64{}), pg, ops, typography.ExtractionConfig{})
	if err != nil {
		t.Fatal(err)
	}
	return text
}
