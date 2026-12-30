package ooxml

import (
	"runtime/debug"
	"strconv"
	"testing"
)

// TestDiagramChainsTakeNoStack follows a chain of points, and one of lengths
// that refer to one another, as long as a hostile part states: a stack that
// overflows ends the process, which no caller recovers from.
func TestDiagramChainsTakeNoStack(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(4 << 20))
	const links = 200_000
	name := func(i int) string { return "user" + strconv.Itoa(i) }

	d := &Diagram{}
	for i := range links {
		d.Connections = append(d.Connections, DiagramConnection{Type: "parOf", Src: name(i), Dest: name(i + 1)})
	}
	d.index()
	e := &engine{layoutWork: &layoutWork{ctx: t.Context()}, d: d, root: &DiagramShape{Kids: []*DiagramShape{{Name: "box", W: 900, H: 500}}}}
	if n := e.maxDepth(name(0)); n != links {
		t.Errorf("%d points below the first, want %d", n, links)
	}

	cons := make([]DiagramConstraint, links)
	for i := range cons {
		cons[i] = DiagramConstraint{Type: name(i), For: "des", RefFor: "des", RefType: name(i + 1), Factor: 1}
	}
	cons[links-1].RefType, cons[links-1].RefForName, cons[links-1].Factor = "w", "box", 0.5
	if v, ok := e.desValue(cons, cons[0]); !ok || v != 450 {
		t.Errorf("the length at the start of the chain is %d, %v; want half of 900", v, ok)
	}
}
