package odf

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestChartFromDocument_ChargesTheStyledPoints checks that the points a
// chart:data-point styles are charged to the budget as they are made: 20
// series of one data point repeated 32,000 times, 3 KB of XML, hold 340
// MB, which a budget of 4 MiB refuses before the reader makes them.
func TestChartFromDocument_ChargesTheStyledPoints(t *testing.T) {
	ser := `<chart:series chart:style-name="s1" chart:values-cell-range-address="Sheet1.B2:Sheet1.B3"><chart:data-point chart:style-name="dp" chart:repeated="32000"/></chart:series>`
	root, err := ParseXML(context.Background(), []byte(chartContent(chartStyles, "line", "", strings.Repeat(ser, 20))))
	if err != nil {
		t.Fatal(err)
	}
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 4 << 20})
	defer done()
	if _, err := ChartFromDocument(ctx, root, nil); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("err = %v, want the budget's refusal", err)
	}
	if mem.Peak() > 4<<20 {
		t.Errorf("peak %d past the budget", mem.Peak())
	}

	root, err = ParseXML(context.Background(), []byte(chartContent(chartStyles, "line", "", ser)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, mem, done = limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	c, err := ChartFromDocument(ctx, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(c.Groups[0].Series[0].Points); n != 32000 || mem.Held() < int64(n)*chartPointCost {
		t.Errorf("%d points, %d bytes held", n, mem.Held())
	}
}

// TestReadLocalTable_ChargesItsRepetitions checks that the cells a chart's
// table repeats are all kept, and charged before they are made: a row
// repeated 40,000 times gives as many values, and one of 10 million cells
// is refused by a budget of 64 MiB, whose peak stays under it.
func TestReadLocalTable_ChargesItsRepetitions(t *testing.T) {
	table := func(rows, columns string) *Element {
		root, err := ParseXML(context.Background(), []byte(`<table:table `+chartNS+`><table:table-row table:number-rows-repeated="`+rows+`"><table:table-cell table:number-columns-repeated="`+columns+`" office:value-type="float" office:value="2"/></table:table-row></table:table>`))
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	if d := readLocalTable(table("40000", "1"), nil).column(0); len(d.Values) != 40_000 {
		t.Errorf("%d values, want 40000", len(d.Values))
	}
	_, mem, done := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer done()
	readLocalTable(table("1", "10000000"), mem)
	if limits.Field(mem.Err()) != "MaxConvertMemoryBytes" || mem.Peak() > 64<<20 {
		t.Errorf("budget %v, peak %d, want its refusal under it", mem.Err(), mem.Peak())
	}

	// Under the memory of 17 million cells, over that of 2^24: the cells
	// past them are refused, not left out.
	_, mem, end := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 1_620_000_000})
	defer end()
	readLocalTable(table("1", "17000000"), mem)
	if limits.Field(mem.Err()) != "MaxConvertMemoryBytes" {
		t.Errorf("budget %v, want its refusal", mem.Err())
	}
}
