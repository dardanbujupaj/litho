package odf

import (
	"context"
	"errors"
	"fmt"
	"math/bits"
	"runtime"
	"strings"
	"testing"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// TestParseXML_ReadsALargeDocument checks that a document of 1.4 million
// elements, a sheet of a paragraph a cell, parses whole, and that every
// element and piece of text is charged to the memory budget, but no end tag,
// which makes no node, and that a lower budget refuses the document.
func TestParseXML_ReadsALargeDocument(t *testing.T) {
	const cells = 700_000 // two elements and a text each
	src := []byte("<t>" + strings.Repeat("<c><p>1</p></c>", cells) + "</t>")
	ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
	defer done()
	root, err := ParseXML(ctx, src)
	if err != nil {
		t.Fatalf("%d elements: %v", 2*cells+1, err)
	}
	if len(root.Children) != cells {
		t.Errorf("%d cells read, want %d", len(root.Children), cells)
	}
	if got, want := mem.Held(), int64(3*cells+1)*nodeCost; got != want {
		t.Errorf("%d bytes charged, want %d", got, want)
	}
	low, _, stop := limits.WithBudget(context.Background(), models.Limits{MaxConvertMemoryBytes: 64 << 20})
	defer stop()
	if _, err := ParseXML(low, src); !errors.Is(err, limits.ErrMemoryBudget) {
		t.Errorf("under 64 MiB: %v, want ErrMemoryBudget", err)
	}
}

// TestParseXML_ChargeCoversTheTree holds the charge of a tree to what the
// tree holds: no less than its live heap, and no more than half as much again.
// A 32-bit platform is charged as a 64-bit one, whose pointers and lengths take
// twice the bytes.
func TestParseXML_ChargeCoversTheTree(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector's shadow memory is no measure of the heap")
	}
	number := func(i int) string {
		return fmt.Sprintf(`<table:table-cell table:style-name="ce%d" office:value-type="float" office:value="%d.%d" calcext:value-type="float"><text:p>%d.%d</text:p></table:table-cell>`, i%7, i, i%100, i, i%100)
	}
	for name, shape := range map[string]func(i int) string{
		"number cells": number,
		"text cells": func(i int) string {
			return fmt.Sprintf(`<table:table-cell office:value-type="string"><text:p>North %d</text:p></table:table-cell>`, i)
		},
		"bare paragraphs": func(int) string { return `<text:p/>` },
		"styled empty cells": func(i int) string {
			return fmt.Sprintf(`<table:table-cell table:style-name="ce%d" table:number-columns-repeated="%d"/>`, i%7, i%5+2)
		},
		"spans": func(i int) string {
			return fmt.Sprintf(`<text:p text:style-name="P%d">Some words <text:span text:style-name="T%d">and %d more</text:span> of a line</text:p>`, i%9, i%5, i)
		},
		"many attributes": func(i int) string {
			return fmt.Sprintf(`<style:text-properties fo:font-size="12pt" fo:font-weight="bold" fo:font-style="italic" fo:color="#%06x" fo:language="en" fo:country="US" style:font-name="Liberation Sans" style:text-underline-style="solid" style:text-underline-width="auto"/>`, i)
		},
		"long names": func(i int) string {
			return fmt.Sprintf(`<table:%s table:%s="1"/>`, strings.Repeat("a", 100), strings.Repeat("b", 100))
		},
	} {
		var src strings.Builder
		src.WriteString(`<office:body>`)
		for i := range 20_000 {
			src.WriteString(shape(i))
		}
		src.WriteString(`</office:body>`)
		data := []byte(src.String())
		ctx, mem, done := limits.WithBudget(context.Background(), models.Limits{})
		before := liveHeap()
		root, err := ParseXML(ctx, data)
		if err != nil {
			t.Fatal(err)
		}
		held, charged := liveHeap()-before, mem.Held()
		runtime.KeepAlive(root)
		runtime.KeepAlive(data)
		done()
		t.Logf("%s: %d bytes live, %d charged, %.2f", name, held/20_000, charged/20_000, float64(held)/float64(charged))
		most := held + held/2
		if bits.UintSize == 32 {
			most = 2*held + held/2
		}
		if held > charged || charged > most {
			t.Errorf("%s: the tree holds %d bytes, %d charged", name, held, charged)
		}
	}
}

// liveHeap returns the bytes the live objects hold after a collection.
func liveHeap() int64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc) // fits int64: a heap is far below 2^63 bytes
}
