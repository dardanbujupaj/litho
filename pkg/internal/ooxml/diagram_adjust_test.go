package ooxml

import (
	"slices"
	"strings"
	"testing"
)

// TestDiagramAdjustsKeepOnePerIndex states one adjust value many times before
// another: both are read, the first at the last value given.
func TestDiagramAdjustsKeepOnePerIndex(t *testing.T) {
	t.Parallel()
	body := `<dgm:alg type="tx"/><dgm:shape type="rightArrow"><dgm:adjLst>` + strings.Repeat(`<dgm:adj idx="1" val="0.1"/>`, 2*maxDiagramAdjusts) +
		`<dgm:adj idx="1" val="0.2"/><dgm:adj idx="2" val="0.7"/></dgm:adjLst></dgm:shape>`
	d := ParseDiagram(mustParse(t, diagramData("a")), mustParse(t, diagramLayout(body)), nil, nil)
	i := slices.IndexFunc(d.Layout.Kids, func(a *DiagramAtom) bool { return a.Kind == AtomShape })
	if want := []DiagramAdjust{{Idx: 1, Val: 0.2}, {Idx: 2, Val: 0.7}}; i < 0 || !slices.Equal(d.Layout.Kids[i].Adjust, want) {
		t.Errorf("shape %d of %d, want the adjust values %v", i, len(d.Layout.Kids), want)
	}
}
