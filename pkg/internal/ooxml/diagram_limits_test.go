package ooxml

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/internal/testlimit"
	"github.com/gotenberg/litho/pkg/models"
)

// TestDiagramLaysOutEveryPoint lays out more points than any diagram Office
// offers holds: a wide one, a node for each, and an organisation chart as deep
// as its data, past a hundred levels.
func TestDiagramLaysOutEveryPoint(t *testing.T) {
	t.Run("wide", func(t *testing.T) {
		texts := make([]string, 12_000)
		for i := range texts {
			texts[i] = fmt.Sprint(i)
		}
		start := time.Now()
		d := ParseDiagram(mustParse(t, diagramData(texts...)), mustParse(t, diagramLayout(`<dgm:alg type="lin"/><dgm:shape/>`+nodeList("rect", ""))), nil, nil)
		n := 0
		for _, k := range d.LayOut(t.Context(), 1<<40, 914400, charFit).Kids {
			if k.Name == "node" {
				n++
			}
		}
		if n != len(texts) {
			t.Errorf("%d nodes laid out, want %d", n, len(texts))
		}
		if took := time.Since(start); took > testlimit.Duration(5*time.Second) {
			t.Errorf("the layout took %v", took)
		}
	})
	t.Run("deep", func(t *testing.T) {
		nodes := make([]hierNode, 150)
		for i := range nodes {
			nodes[i] = hierNode{fmt.Sprint(i), i - 1, false}
		}
		root := ParseDiagram(mustParse(t, hierData(nodes, false)), mustParse(t, hierLayout(`<dgm:alg type="hierRoot"/>`, `<dgm:alg type="hierChild"/>`, ``)), nil, nil).LayOut(t.Context(), 1<<40, 1<<40, nil)
		if got := len(texts(root)); got != len(nodes) {
			t.Errorf("%d levels laid out, want %d", got, len(nodes))
		}
	})
}

// TestDiagramLayoutEndsWithTheConversion lays out definitions that repeat
// themselves: one that refers to itself for the point it stands at lays that
// point out once, one that doubles its atoms at every level of the data is
// refused by the memory budget, and one nested deeper than the conversion
// allows by its depth.
func TestDiagramLayoutEndsWithTheConversion(t *testing.T) {
	nodes := make([]hierNode, 200)
	for i := range nodes {
		nodes[i] = hierNode{fmt.Sprint(i), i - 1, false}
	}
	chain := hierData(nodes, false)
	twice := hierLayout(`<dgm:alg type="hierRoot"/>`, `<dgm:alg type="hierChild"/>`, ``)
	ref := strings.Index(twice, `<dgm:forEach ref=`)
	if ref < 0 {
		t.Fatal("the layout repeats no for-each")
	}
	end := ref + strings.Index(twice[ref:], ">") + 1
	twice = twice[:end] + twice[ref:end] + twice[end:]
	for _, c := range []struct {
		name, data, layout string
		limits             models.Limits
		field              string
	}{
		{"itself", diagramData("a", "b"), diagramLayout(`<dgm:alg type="lin"/><dgm:shape/><dgm:forEach name="f" axis="self">` + nodeList("rect", "") + `<dgm:forEach ref="f"/><dgm:forEach ref="f"/></dgm:forEach>`), models.Limits{}, ""},
		{"doubled", chain, twice, models.Limits{MaxConvertMemoryBytes: 16 << 20}, "MaxConvertMemoryBytes"},
		{"deep", chain, hierLayout(`<dgm:alg type="hierRoot"/>`, `<dgm:alg type="hierChild"/>`, ``), models.Limits{MaxConvertDepth: 100}, "MaxConvertDepth"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, mem, done := limits.WithBudget(t.Context(), c.limits)
			defer done()
			root := ParseDiagram(mustParse(t, c.data), mustParse(t, c.layout), nil, nil).LayOut(ctx, 6000, 6000, nil)
			if c.field == "" {
				if mem.Err() != nil || len(root.Kids) != 3 {
					t.Errorf("%d kids and %v, want the background and two nodes", len(root.Kids), mem.Err())
				}
				return
			}
			if got := limits.Field(mem.Err()); got != c.field {
				t.Errorf("the layout ended with %v, want one %s raises", mem.Err(), c.field)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := &layoutWork{ctx: ctx}
	if !w.stepN(layoutStepCheck) || !errors.Is(ctx.Err(), context.Canceled) {
		t.Error("the layout goes on once its context ended")
	}
}
