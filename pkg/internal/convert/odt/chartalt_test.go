package odt

import (
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/odf"
	"github.com/gotenberg/litho/pkg/models"
)

// chartObject returns the builder of a document holding one chart object of
// the plot area plot, and the object.
func chartObject(t *testing.T, plot string) (*builder, *odf.Element) {
	t.Helper()
	body := `<text:p><draw:frame><draw:object><office:document xmlns:chart="urn:oasis:names:tc:opendocument:xmlns:chart:1.0" office:mimetype="application/vnd.oasis.opendocument.chart">` +
		`<office:automatic-styles><style:style style:name="pt" style:family="chart"/></office:automatic-styles>` +
		`<office:body><office:chart><chart:chart chart:class="chart:bar"><chart:plot-area>` + plot +
		`</chart:plot-area></chart:chart></office:chart></office:body></office:document></draw:object></draw:frame></text:p>`
	b := newTestBuilder(t, doc{body: body})
	return b, odfBody(b).Child(odf.NSText, "p").Child(odf.NSDraw, "frame").Child(odf.NSDraw, "object")
}

// A chart past the conversion's memory budget ends the conversion.
func TestObjectAlt_RecordsTheBudget(t *testing.T) {
	b, obj := chartObject(t, `<chart:series><chart:data-point chart:repeated="1000000" chart:style-name="pt"/></chart:series>`)
	ctx, _, done := limits.WithBudget(t.Context(), models.Limits{MaxConvertMemoryBytes: 1 << 20})
	defer done()
	b.ctx = ctx
	b.objectAlt(obj)
	if b.err == nil {
		t.Error("no error for a chart past the memory budget")
	}
}

// The language of the descriptions resolves once, however many charts
// there are.
func TestObjectAlt_ResolvesStandardOnce(t *testing.T) {
	b, obj := chartObject(t, `<chart:series/>`)
	for range 10 {
		if alt, _ := b.objectAlt(obj); alt == "" {
			t.Fatal("the chart is not described")
		}
	}
	if b.resolved != 1 {
		t.Errorf("%d paragraph styles resolved, want 1", b.resolved)
	}
}

// A chart is read once, however many frames show it.
func TestChartOf_ReadOnce(t *testing.T) {
	b, obj := chartObject(t, `<chart:series/>`)
	first, err := b.chartOf(obj)
	if first == nil || err != nil {
		t.Fatalf("chart %v, error %v", first, err)
	}
	if again, _ := b.chartOf(obj); again != first {
		t.Error("the chart was read again")
	}
}
