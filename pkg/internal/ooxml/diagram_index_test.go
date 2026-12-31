package ooxml

import (
	"reflect"
	"testing"
)

// TestDiagramIndexOfParentsInACircle indexes points whose parents run in a
// circle, each presented by its own presentation point: the depths come out
// alike however often the diagram is read.
func TestDiagramIndexOfParentsInACircle(t *testing.T) {
	want := map[string][]presItem{"p1": {{src: "a", depth: 2}}, "p2": {{src: "b", depth: -1}}, "p3": {{src: "c", depth: 1}}}
	for range 50 {
		d := &Diagram{}
		for _, c := range [][2]string{{"b", "a"}, {"c", "b"}, {"a", "c"}} {
			d.Connections = append(d.Connections, DiagramConnection{Type: "parOf", Src: c[1], Dest: c[0], ParTrans: "t", SibTrans: "s"})
		}
		for p, src := range map[string]string{"p1": "a", "p2": "b", "p3": "c"} {
			d.Connections = append(d.Connections, DiagramConnection{Type: "presOf", Src: src, Dest: p})
		}
		if d.index(); !reflect.DeepEqual(d.presOf, want) {
			t.Fatalf("presented points %v, want %v", d.presOf, want)
		}
	}
}
